# 自托管 Atrace

准备 Go 1.27.3 和 Bun。在源码目录运行：

```bash
(cd client/web && bun install --frozen-lockfile && bun run build)
(cd server && mkdir -p build && CGO_ENABLED=0 go build -trimpath -o build/atrace-server ./cmd/atrace-server)
```

启动服务。核心目录放所有采集来的数据，令牌库放访问令牌，备份时保留这两处：

```bash
./server/build/atrace-server serve \
  --db ./data/tokens.sqlite --core-dir ./data/core \
  --web-dir ./client/web/build \
  --addr 127.0.0.1:8184 --site-title 'My Notes'
```

可选参数：`--site-footer <HTML>` 页脚。本机试用可以加 `--dev-no-auth`，核心就不再要求令牌，只在可信网络里使用（视图层的主人功能仍要令牌）。

主人和数据源都用令牌。主人的令牌是 `admin`，数据源的可以限制到某个来源（例如 `write:pi-air`）：

```bash
./server/build/atrace-server token create --db ./data/tokens.sqlite --scope admin
./server/build/atrace-server token create --db ./data/tokens.sqlite --scope 'write:*'
```

网页上用主人令牌登录。核心和视图层的接口见 [core.md](core.md) 和 [view.md](view.md)。

## 数据源

数据源是运行在你电脑上、把数据送进服务的程序，用 `ATRACE_SERVER` 和 `ATRACE_TOKEN` 连接。本仓库的数据源在 `client/sources/`：Codex、Claude Code、Pi、Agy 读本机会话文件，微博、小红书、X、B 站、知乎通过 Ego 浏览器读已登录的会话。写法和协议见[数据源指南](../client/sources/AGENTS.md)，网页怎么显示各来源的内容见[渲染器](renderers.md)。

桌面运行器（`client/app`）按各数据源的 `config.json` 里的 `cron` 定时运行它们，（按需刷新还没有接入新核心）。每台电脑装一个运行器，指向同一个服务。在 Apple Silicon Mac 上运行 `bash client/app/build.sh` 构建。
