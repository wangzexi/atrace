# 编写 Atrace 数据源

> 所有数据源都按 [docs/core.md](../../docs/core.md) 提交：每条记录一次 `POST /api/records`，文件先 `PUT /api/files/{sha256}`。`claude`、`weibo` 分别是本机会话和平台数据源的参考。

每个平台、每种角色各建一个独立数据源。例如，归档自己的内容用 `notes`，归档另一个人的内容用 `notes-user`。每个数据源自行处理平台格式、权限、限速和同步游标。各数据源之间不共享代码。

本目录里的数据源就是参考实现：`weibo`、`weibo-user`、`xiaohongshu`、`xiaohongshu-user`、`x`、`bilibili`、`zhihu`、`github`、`douyin` 是用 Ego 浏览器读已登录会话的平台数据源（JavaScript），`blog` 下载公开 GitHub 仓库的归档读文章（不需要登录和浏览器，JavaScript），`codex`、`pi`、`claude`、`agy` 是读本机会话文件的数据源（Go）。照最接近的一个复制，再改。

## 安装和运行

在 `~/.atrace/sources/` 或 `ATRACE_SOURCES` 指定的目录中建一个文件夹。文件夹名就是 `source`。每个文件夹包含以下文件。

- `config.json` 必须有设备本地时区的五段 `cron`。可选的 `paused` 为真时暂停运行。其他键由数据源自行读取。
- 入口是可执行文件 `run` 或 `index.mjs`。两者同时存在时优先执行 `./run`，否则执行 `bun index.mjs`。工作目录是该文件夹。

```json
{"cron":"15 */6 * * *","paused":false,"account":"alex"}
```

App 自动发现变化，定时任务和手动任务共用一个先进先出的串行队列。每次最多运行 60 分钟。

手动运行就是在文件夹里直接启动它，不经过 App，也不需要 `atrace` 命令：

```sh
cd ~/.atrace/sources/notes
ATRACE_SERVER=… ATRACE_TOKEN=… ATRACE_SOURCE=notes ATRACE_TARGET=abc bun index.mjs
```

平台数据源加 `--dry-run` 只打印，不提交。

| 环境变量 | 含义 |
| --- | --- |
| `ATRACE_SERVER` | 核心地址 |
| `ATRACE_TOKEN` | 具有 `write:<source>` 或 `write:*` 权限的 Bearer 令牌。开发环境关闭认证时可为空 |
| `ATRACE_SOURCE` | 文件夹名，用作每条记录的来源 |
| `ATRACE_DEVICE` | 设备显示名，默认本机名 |
| `ATRACE_TARGET` | 可选，逗号分隔的编号。只同步这些目标 |
| `ATRACE_FULL` | 手动请求全量同步时为 `1` |

## 编号

同一个来源里，`id` 就是这条东西的身份，同一件事每次要得到同一个。

- 帖子、评论用平台自己的编号；编号只在类型内唯一时把类型写进去（`answer:123`、`video:BV…`）。
- 点赞、收藏：`like:<账号>:<目标>`、`bookmark:<账号>:<目标>`，同一个目标放进几个收藏夹也只是一条。
- 转发（带不带评语都是 `repost`）：用转发那条自己的编号。
- 会话里的消息：`<会话>/<消息>`。
- 账号：平台的用户编号，`name` 取显示名，没有就用编号。

## 本机会话数据源

`codex`、`pi`、`claude`、`agy` 用 `<名字>-source sync` 运行，`--server`、`--token`、`--source`、`--device` 指定去处，`--target` 只同步指定会话，`ATRACE_SELF_NAME` 是本人显示名。只存文字和工具名。

## 写入

一条记录一次 `POST /api/records`，形状见 [docs/core.md](../../docs/core.md)：每个类型的键写全，没有的值写 `null` 或 `[]`，不写空字符串。保持 `(source, id)` 稳定。收到成功响应后再推进游标。被拒绝时响应里有每处错误的位置和改法，原样放进报错。提交前过滤密钥和思考过程，工具调用只保留工具名。附件先下载，算 SHA-256，`HEAD`/`PUT /api/files/{sha256}` 上传（`PUT` 必须带 `Content-Type`），记录的 `files` 里按哈希引用，`original_url` 写不带签名的稳定地址。数据源不知道谁是“我”：本人是哪个账号，由使用者在视图层选。

| 退出码 | App 行为 |
| --- | --- |
| 0 | 成功，按计划继续 |
| 10 | 显示未登录，停止重试。登录后更新数据源文件或重启 App |
| 11 | 显示平台限制，停止调度，直到数据源文件变化或 App 重启 |
| 其他 | 错误，按指数退避重试 |

一条记录是它当前内容的完整快照：正文、属性和附件整份替换。拿不到完整内容时不要发这条内容，只发赞、收藏这类动作本身。

测试只用小型合成样本，不抓取完整历史。
