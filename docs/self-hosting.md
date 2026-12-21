# 自托管 Atrace

准备 Go 1.27.3 和 Bun。在源码目录运行：

```bash
(cd client/web && bun install --frozen-lockfile && bun run build)
(cd server && mkdir -p build && CGO_ENABLED=0 go build -trimpath -o build/atrace-server ./cmd/atrace-server)
```

启动服务。档案数据库和媒体目录由你指定，备份时保留它们：

```bash
./server/build/atrace-server serve \
  --db ./data/archive.sqlite --blobs ./data/blobs \
  --web-dir ./client/web/build \
  --addr 127.0.0.1:8184 --site-title 'My Notes'
```

可选参数：`--site-footer <HTML>` 页脚。本机试用可以加 `--dev-no-auth`，它不要求登录，只在可信网络里使用。

微博和小红书渲染器从 `--web-dir` 下的 `assets/emoji/` 读取表情图片。部署时可以把这个目录链接到单独保存的表情资源目录，文件名使用渲染器词典中的标识。

给数据源生成写入令牌（`--scope` 可以限制到某个来源，例如 `write:pi-air`）：

```bash
./server/build/atrace-server token create --db ./data/archive.sqlite --blobs ./data/blobs --scope 'write:*'
```

## 数据源

数据源是运行在你电脑上、把数据送进服务的程序，用 `ATRACE_SERVER` 和 `ATRACE_TOKEN` 连接。本仓库的数据源在 `client/sources/`：Codex、Claude Code、Pi、Agy 读本机会话文件，微博、小红书、X、B 站、知乎通过 Ego 浏览器读已登录的会话。写法和协议见[数据源指南](../client/sources/AGENTS.md)，网页怎么显示各来源的内容见[渲染器](renderers.md)。

桌面运行器（`client/app`）按各数据源的 `config.json` 里的 `cron` 定时运行它们，并转发 `refresh`。每台电脑装一个运行器，指向同一个服务。在 Apple Silicon Mac 上运行 `bash client/app/build.sh` 构建。
