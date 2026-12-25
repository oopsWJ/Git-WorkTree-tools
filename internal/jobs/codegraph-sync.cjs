'use strict';

// 使用已安装的 CodeGraph SDK 获取实际同步结果，避免 CLI 在锁冲突时返回 0
// 被误认为已经同步。由 bundled Node 运行，无需额外 npm install。
const [libraryPath, projectPath] = process.argv.slice(2);

(async () => {
  const CodeGraph = require(libraryPath).default;
  const graph = await CodeGraph.open(projectPath);
  try {
    const result = await graph.sync();
    if (result.filesChecked === 0) {
      throw new Error('Sync did not inspect any files (lock conflict or empty project); use full initialization');
    }
    if (graph.getIndexState() !== 'complete') {
      throw new Error('Index is not complete after sync');
    }
    console.log(JSON.stringify(result));
  } finally {
    graph.destroy();
  }
})().catch(error => {
  console.error(error.stack || String(error));
  process.exitCode = 1;
});
