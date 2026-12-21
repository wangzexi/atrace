# 核心

核心只管存数据：**数据源交上来的每一个不同的快照都留着，读的时候给最后收到的那个。** 列表、搜索、时间线、删除、公开、人物、通知是核心之上的视图层，不在这里。

服务端已经按这一页实现（[server/core](../server/core)），启动时加 `--core-dir <目录>` 开启；不兼容旧接口和旧数据。目前只有 Claude Code 数据源用它。夹具在 [server/behavior/testdata](../server/behavior/testdata)。

## 接口

| 接口 | 做什么 | 谁能用 |
|---|---|---|
| `POST /api/records` | 提交一条记录，返回 `{"result": "new" \| "changed" \| "duplicate"}` | 数据源（只能写自己的来源）、主人 |
| `HEAD` `PUT /api/files/{sha256}` | 查有没有、上传文件（上限 1 GB） | 数据源、主人 |
| `GET /api/records/{来源}/{ID}` | 最新版；`?history=1` 返回所有版本和原始数据 | 主人 |
| `GET /api/files/{sha256}` | 取文件 | 主人 |

## 记录

一次提交一条，一个 JSON 对象。**一个意思只有一种写法，服务端不做任何转换**：不补默认值，不把几种写法当成一种。

每种类型只有两个形状，介于两者之间的报错：

- **完整记录**：这个类型的所有键，一个不多、一个不少。
- **空记录**：恰好 `type` `source` `id` `raw` 四个键，表示这条现在没有内容了（原平台删了、你取消了赞）。

一个请求只要出现了该类型的任何一个其他键，就按完整记录检查。

```json
{"type":"post","source":"weibo","id":"1","author":"u1","text":"爬山","title":null,"url":null,"files":[],"ts":null,"raw":null}
{"type":"post","source":"weibo","id":"1","raw":null}
```

八种类型分四类。完整记录的键（所有类型都另有 `type` `source` `id` `raw`）：

| 类别 | 类型 | 键 |
|---|---|---|
| 公开发的内容 | `post` | `author` `text` `title` `url` `files` `ts` |
| | `comment`、`repost` | `author` `ref` `text` `url` `files` `ts` |
| 对话里的话 | `message` | `author` `session` `ref` `text` `files` `tools` `ts` |
| 动作 | `like`、`bookmark` | `author` `ref` `ts` |
| 背景资料 | `account` | `name` `is_self` |
| | `session` | `title` `head` `meta` `ts` |

每个键的值：

| 键 | 值 |
|---|---|
| `type` `source` `id` `author` `session` | 字符串 |
| `ref`（指向哪条） | 字符串；只有消息可以是 `null`（第一句没有上一句） |
| `name`（账号名） | 字符串 |
| `text` `title` `url` | 字符串或 `null` |
| `head`（会话当前分支末尾） | 字符串或 `null` |
| `is_self` | `true` 或 `false` |
| `ts`（发生时间，Unix 毫秒） | 正整数或 `null`（不知道） |
| `files` `tools` | 数组，没有就是 `[]` |
| `meta` | 对象，恰好 `platform` `cwd` `device` `environment` 四个键，各为字符串或 `null` |
| `raw`（平台返回的原样） | 任意 JSON，没有就是 `null` |

`files` 的每一项恰好五个键：`kind`（字符串）、`sha256`、`original_url`、`name`、`still_sha256`（实况照片的静态图）。后四个可以是 `null`，但 `sha256` 和 `original_url` 不能同时是 `null`。`tools` 的每一项是字符串。

- 字符串不能是空的，不能含空字符。没有值写 `null`，不写 `""`。
- 整数直接写，不带小数点和指数，不超过 2^53−1。
- `sha256` 是 64 位小写十六进制。
- 同一个键不能写两遍。
- `source` 只用小写字母、数字和 `-`。
- ID（`id` `author` `ref` `session` `head`）要能原样放进读取地址：不含空格、控制字符、`?` `#` `%`，按 `/` 分开后没有空段、`.` 或 `..`。

## 文件

`PUT /api/files/{sha256}` 必须带 `Content-Type`，写成小写的 `类型/子类型`，不带参数；`curl` 默认带的 `application/x-www-form-urlencoded` 不算。文件内容按哈希认定，永远不变；类型以最后一次上传的为准，传错了重传一次就改过来。`GET` 带回这个类型。记录里不写文件类型。

## 读出来的样子

`GET` 返回提交时的所有键，只少一个 `raw`；`null` 和 `[]` 原样在。

`?history=1` 返回 `{"versions": [按先后的每一版]}`，每一版另带 `received_at`（这一版的入库时间，Unix 毫秒）。提交时不传它。查询参数只认 `history=1`。任何接口都读不到 `raw`。

## 原始数据归档

`raw` 只写不读，留给人事后翻查。核心目录里的 `raw.jsonl` 每行一份：`{"source", "id", "received_at", "data"}`。写到 1 GB 就整个用 zstd 压成 `raw-0001.jsonl.zst`（依次编号），之后不再改动。查的时候直接 `zstdcat raw-*.jsonl.zst | grep …`。这些文件挪走或删掉，任何接口的行为都不变。

和这条记录上一次写进当前文件的内容相同就不再写；封存之后再次提交会在新文件里重新写一份。

## 规则

1. 除了 `raw`，任何键的值不同就多一个版本。旧版本不改不删。
2. 最新版是最后收到的那个。
3. `(source, id)` 认定一条记录，由数据源保证唯一。同一个认定换了类型，拒收。
4. 缺文件拒收。`author`、`ref`、`session` 指向的东西可以还没交，核心不代建。
5. 原始数据单独归档；只有它变了，结果是 `duplicate`。`null` 不留。
6. 原样存，不改不补。有一处不对就整条拒收。
7. 核心没有删除。

## 出错时

像编译器一样：指出哪里、期望什么、实际是什么、怎么改，一次报全。目的是让调用方（多半是写数据源的 AI）看一次就能改对。除 `HEAD` 外，所有拒绝都是这个结构：

```json
{"errors": [{
  "code": "unknown", "path": "/txet", "line": 1, "column": 58, "suggest": "text",
  "message": "post 没有 txet 这个键",
  "hint": "把 txet 改成 text"
}]}
```

| 项 | 内容 |
|---|---|
| `code` | 见下表 |
| `path` | 出错位置的 JSON Pointer，如 `/files/0/sha256`；和某个键无关时是 `""` |
| `line` `column` | 在请求体里的位置，从 1 数，列按字符数。缺键指向应该包含它的对象的 `{`。语法错指向第一个让它不再可能是合法 JSON 的字符，没写完就指向末尾之后一格。字符指 Unicode 码点。和请求体无关时不带 |
| `expected` `got` | 期望的类型或值、实际的值（请求体里的原文）。没有可比的就不带 |
| `suggest` | 拼错时想写的是哪个：和允许的键或类型名编辑距离不超过 2。写的是别的类型的键（如给赞带 `text`）不算拼错 |
| `message` `hint` | 必有：哪里不对、怎么改。措辞不属于接口约定 |

| 状态 | `code` | 什么时候 |
|---|---|---|
| 400 | `syntax` | 请求体不是合法的 UTF-8 JSON，只报第一处 |
| 400 | `missing` `unknown` `duplicate` `invalid` | 缺键、多键、键写两遍、值不对 |
| 400 | `hash_mismatch` | 上传内容和地址里的哈希不一样 |
| 401 | `unauthorized` | 没有令牌 |
| 403 | `forbidden` | 写别人的来源，或这个令牌不能读 |
| 404 | `not_found` | 没有这条记录或文件 |
| 409 | `conflict` | 同一个认定换了类型 |
| 413 | `too_large` | 记录超过 4 MiB，文件超过 1 GB |
| 422 | `missing_file` | 引用的文件还没传，每个缺的报一条 |

提交记录时按这个顺序检查：401、413、`syntax`、403，任何一项不过就到此为止；之后格式、类型冲突、缺文件**一起报全**，状态码取其中最靠前的（400、409、422）。错误按在请求体里的位置排列，位置相同的按 `path` 字母序。`type` 缺失或不认识时，只检查 `type` `source` `id`。

## 谁负责什么

| | 数据源 | 核心 |
|---|---|---|
| 来源名 | 自己起，稳定不变；同一平台的几个数据源要约定共用一个 | 当命名空间，令牌只能写自己的来源 |
| ID | 在来源内唯一，同一件事每次得到同一个（需要时把类型写进去，如 `answer:123`） | 只按 `(source, id)` 认定 |
| 内容 | 按形状写全；不带每次都变的值（计数、带签名的网址）；没读全就别交 | 对照上面的形状检查 |
| 去重 | 两个数据源采同一批内容要靠约定避免 | 不管 |
| 没了 | 平台明确说没了才交空记录 | 当作又一个版本 |

## 内部控制点

实现可以自由决定表名、字段、索引和存储类型，但要守住这六条：

1. 版本只增：版本表用触发器禁止修改和删除。
2. `(source, id)` 有唯一约束。
3. “最新版”只有一处实现。
4. 原始数据不进数据库，只追加到归档文件，归档单向指向记录。删掉归档，其他一切照常。
5. 文件按哈希存，写过就不覆盖。
6. 核心库只放采集来的事实，视图层只读打开它，自己的数据放别处。

这几条由 [core_test.go](../server/core/core_test.go) 检查。
