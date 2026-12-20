# Ariadne Desktop 第三方组件

## 运行时

| 组件 | 版本 | 许可证 | 用途 |
| --- | --- | --- | --- |
| [meniscus-glass](https://github.com/YuanYeYouTao/meniscus-glass/tree/f94f0e28a53a32ae4096c7de6daa042953c521c4) | v0.2.3 | AGPL-3.0-only | 语境栏的玻璃材质、样式与 SVG 滤镜 |
| [Electron](https://github.com/electron/electron/releases/tag/v42.11.16) | 42.11.16 | MIT | 主进程、预载和渲染环境 |
| [React、React DOM](https://react.dev/) | 19.3.1 | MIT | 界面和交互 |
| scheduler | 0.28.0 | MIT | React DOM 调度 |

meniscus-glass © 2026 Yuki Contributors。使用上游标签，安装时由 npm 构建。锁文件记录的提交为 `f94f0e28a53a32ae4096c7de6daa042953c521c4`。完整许可文本见 [上游 LICENSE](https://github.com/YuanYeYouTao/meniscus-glass/blob/f94f0e28a53a32ae4096c7de6daa042953c521c4/LICENSE) 和安装目录 `node_modules/meniscus-glass/LICENSE`。

Electron © Electron contributors，© 2013–2020 GitHub Inc.。二进制包中的 `LICENSE` 和 `LICENSES.chromium.html` 分别列出 Electron 和 Chromium 随附组件的许可声明。

React、React DOM 和 scheduler © Meta Platforms, Inc. and affiliates.。完整许可文本见各包安装目录下的 `LICENSE`。

## 构建与测试

| 包 | 版本 | 许可证 |
| --- | --- | --- |
| electron-vite | 6.0.0 | MIT |
| vite | 8.3.7 | MIT |
| @vitejs/plugin-react | 6.1.2 | MIT |
| typescript | 5.9.3 | Apache-2.0 |
| @types/node | 22.20.5 | MIT |
| @types/react、@types/react-dom | 19.3.0 | MIT |
| vitest | 5.0.5 | MIT |
| jsdom | 26.1.0 | MIT |
| @playwright/test | 1.64.1 | Apache-2.0 |

依赖树和包来源见 [package-lock.json](package-lock.json)。各依赖的许可文件随 npm 包安装。
