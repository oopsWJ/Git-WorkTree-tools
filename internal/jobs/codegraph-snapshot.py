"""为 gwt 生成独立 SQLite 快照；不复制 daemon、锁、WAL/SHM 等运行文件。"""

import argparse
from contextlib import closing
import os
from pathlib import Path
import sqlite3
import sys
import time


# 仅复用已核验的格式；升级到未知版本自动回退 CLI init，不猜测内部兼容性。
SUPPORTED_FORMATS = {"1.3.1": (7, "24")}


def check_snapshot(connection, version):
    schema, extraction = SUPPORTED_FORMATS[version]
    metadata = dict(connection.execute("SELECT key, value FROM project_metadata"))
    if metadata.get("index_state") != "complete":
        raise ValueError("源索引未完成")
    if metadata.get("indexed_with_version") != version:
        raise ValueError("源索引与当前 CodeGraph 版本不同")
    if metadata.get("indexed_with_extraction_version") != extraction:
        raise ValueError("源索引提取格式不兼容")
    if connection.execute("SELECT MAX(version) FROM schema_versions").fetchone()[0] != schema:
        raise ValueError("源索引数据库格式不兼容")
    for table, column in (("files", "path"), ("nodes", "file_path"), ("unresolved_refs", "file_path")):
        # 拒绝绝对路径或穿越项目根的路径；这些库不能作为可迁移快照。
        for (value,) in connection.execute(f"SELECT DISTINCT {column} FROM {table}"):
            value = value.replace("\\", "/")
            if value.startswith("/") or ":" in value or ".." in value.split("/"):
                raise ValueError("源索引含项目外路径")
    if connection.execute("PRAGMA quick_check").fetchall() != [("ok",)]:
        raise ValueError("快照完整性校验失败")


def snapshot(source, destination, version, timeout=60):
    if version not in SUPPORTED_FORMATS:
        raise ValueError(f"尚未验证 CodeGraph {version} 的快照格式")
    source = source.resolve(strict=True)
    destination = destination.absolute()
    if destination.exists() or destination.is_symlink():
        raise ValueError("快照目标必须是新的临时文件")
    lock = source.parent / "codegraph.lock"
    started = time.monotonic()
    owned_lock = False
    created = False
    try:
        # 与 CodeGraph 1.3.1 的 PID 锁协议协作；不夺取、清除他人的锁。
        # SQLite backup 保证数据库一致性，这把锁额外保护整个索引更新流程。
        with lock.open("x", encoding="ascii") as lock_file:
            owned_lock = True
            lock_file.write(str(os.getpid()))
            lock_file.flush()
        with closing(sqlite3.connect(source.as_uri() + "?mode=ro", uri=True, timeout=5)) as reader:
            reader.execute("PRAGMA query_only=ON")
            with destination.open("xb"):
                created = True
            writer = sqlite3.connect(destination)
            try:
                def progress(status, remaining, total):
                    if time.monotonic() - started > timeout:
                        raise TimeoutError("快照超过时限，回退初始化")
                    # CodeGraph 会把两分钟前的锁判为过期；持续刷新本任务的锁。
                    if lock.read_text(encoding="ascii").strip() != str(os.getpid()):
                        raise RuntimeError("源索引锁已变更")
                    os.utime(lock, None)

                reader.backup(writer, pages=512, progress=progress, sleep=0.05)
                # 交付独立数据库，确保快照自身也没有尚未合并的 sidecar。
                writer.execute("PRAGMA journal_mode=DELETE")
                check_snapshot(writer, version)
            finally:
                writer.close()
        return destination
    except BaseException:
        if created:
            # 只清理此次以独占创建方式获得的临时文件。
            for suffix in ("", "-wal", "-shm", "-journal"):
                Path(str(destination) + suffix).unlink(missing_ok=True)
        raise
    finally:
        if owned_lock:
            try:
                if lock.read_text(encoding="ascii").strip() == str(os.getpid()):
                    lock.unlink()
            except FileNotFoundError:
                pass


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("destination", type=Path)
    parser.add_argument("version")
    args = parser.parse_args()
    try:
        snapshot(args.source, args.destination, args.version)
        print("CodeGraph snapshot ready")
    except Exception as error:
        print(f"Snapshot unavailable: {error}", file=sys.stderr)
        sys.exit(2)
