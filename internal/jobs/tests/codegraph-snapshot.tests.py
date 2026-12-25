"""用真实 WAL 数据库验证快照边界，无需运行 CodeGraph 或修改用户索引。"""

import importlib.util
from contextlib import closing
import os
from pathlib import Path
import sqlite3
import shutil
import tempfile
import unittest
import uuid

spec = importlib.util.spec_from_file_location("snapshot", Path(__file__).parents[1] / "codegraph-snapshot.py")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class SnapshotTests(unittest.TestCase):
    def setUp(self):
        # Python 3.14 的 Windows mode=0700 临时目录会剥离沙箱 SID 的继承权限。
        # 使用已解析的临时根并继承 ACL，测试目录仍以随机 UUID 严格隔离。
        self.root = Path(tempfile.gettempdir()).resolve() / ("gwt-snapshot-" + uuid.uuid4().hex)
        self.root.mkdir(mode=0o777)
        self.source = self.root / "codegraph.db"
        self.target = self.root / "snapshot.db"
        self.writer = sqlite3.connect(self.source)
        self.writer.execute("PRAGMA journal_mode=WAL")
        self.writer.execute("PRAGMA wal_autocheckpoint=0")
        self.writer.executescript("""
            CREATE TABLE project_metadata(key TEXT PRIMARY KEY, value TEXT);
            CREATE TABLE schema_versions(version INTEGER);
            CREATE TABLE files(path TEXT);
            CREATE TABLE nodes(file_path TEXT);
            CREATE TABLE unresolved_refs(file_path TEXT);
            INSERT INTO schema_versions VALUES (7);
            INSERT INTO files VALUES ('src/main.py');
        """)
        self.writer.executemany("INSERT INTO project_metadata VALUES (?, ?)", [
            ("index_state", "complete"), ("indexed_with_version", "1.3.1"),
            ("indexed_with_extraction_version", "24"),
        ])
        self.writer.commit()

    def tearDown(self):
        self.writer.close()
        assert self.root.parent == Path(tempfile.gettempdir()).resolve()
        assert self.root.name.startswith("gwt-snapshot-")
        shutil.rmtree(self.root)

    def test_wal_snapshot_includes_committed_pages_and_is_independent(self):
        self.assertGreater(Path(str(self.source) + "-wal").stat().st_size, 0)
        module.snapshot(self.source, self.target, "1.3.1")
        with closing(sqlite3.connect(self.target)) as copied:
            self.assertEqual(copied.execute("SELECT path FROM files").fetchall(), [("src/main.py",)])
            copied.execute("INSERT INTO files VALUES ('target-only.py')")
            copied.commit()
        self.assertEqual(self.writer.execute("SELECT count(*) FROM files").fetchone()[0], 1)
        self.assertFalse((self.root / "codegraph.lock").exists())
        self.assertFalse(Path(str(self.target) + "-wal").exists())

    def test_busy_source_does_not_remove_another_process_lock(self):
        lock = self.root / "codegraph.lock"
        lock.write_text(str(os.getpid()))
        with self.assertRaises(FileExistsError):
            module.snapshot(self.source, self.target, "1.3.1")
        self.assertEqual(lock.read_text(), str(os.getpid()))
        self.assertFalse(self.target.exists())

    def test_incomplete_and_incompatible_sources_fall_back(self):
        for key, value in (("index_state", "partial"), ("indexed_with_extraction_version", "23"), ("indexed_with_version", "1.2.0")):
            with self.subTest(key=key):
                previous = self.writer.execute("SELECT value FROM project_metadata WHERE key=?", (key,)).fetchone()[0]
                self.writer.execute("UPDATE project_metadata SET value=? WHERE key=?", (value, key))
                self.writer.commit()
                with self.assertRaises(ValueError):
                    module.snapshot(self.source, self.target, "1.3.1")
                self.assertFalse(self.target.exists())
                self.assertFalse((self.root / "codegraph.lock").exists())
                self.writer.execute("UPDATE project_metadata SET value=? WHERE key=?", (previous, key))
                self.writer.commit()

    def test_unknown_version_never_opens_source_or_creates_lock(self):
        with self.assertRaises(ValueError):
            module.snapshot(self.source, self.target, "99.0.0")
        self.assertFalse((self.root / "codegraph.lock").exists())

    def test_never_overwrites_existing_destination(self):
        self.target.write_text("keep me")
        with self.assertRaises(ValueError):
            module.snapshot(self.source, self.target, "1.3.1")
        self.assertEqual(self.target.read_text(), "keep me")

    def test_absolute_paths_are_not_reused(self):
        self.writer.execute("INSERT INTO nodes VALUES ('E:/source/main.py')")
        self.writer.commit()
        with self.assertRaises(ValueError):
            module.snapshot(self.source, self.target, "1.3.1")
        self.assertFalse(self.target.exists())

    def test_backup_timeout_releases_own_lock(self):
        with self.assertRaises(TimeoutError):
            module.snapshot(self.source, self.target, "1.3.1", timeout=-1)
        self.assertFalse(self.target.exists())
        self.assertFalse((self.root / "codegraph.lock").exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
