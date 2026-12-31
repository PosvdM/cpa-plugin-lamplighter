# 开发

## 环境

- Go 1.26（与 CPA v8 一致）。
- 构建动态库需要 cgo 和目标平台的 C 编译器。Linux 版本在 `golang:1.26-bookworm` 中构建，与 CPA 官方镜像（Debian 12）使用相同的 glibc；macOS 版本用 Xcode 的 clang，Windows 版本用 MinGW-w64 的 gcc。
- 运行测试不需要 cgo。`internal/` 下的包都是纯 Go，可以在 Windows、macOS 或 Linux 上测试；只有根目录的 `main.go` 需要 cgo。

## 测试

```bash
go vet ./internal/...
go test ./internal/...
go test -race ./internal/...
node --check internal/web/page.js
node --test internal/web/page_test.cjs
```

测试使用假的宿主和 HTTP 服务器，不会发送真实请求。

推送到 `main` 和 PR 时，GitHub Actions（`.github/workflows/ci.yml`）在 Linux 上检查 `gofmt -l .` 的输出为空，并运行 vet、带 race 检查的测试、Node.js 语法检查和页面测试。race 检查需要 C 编译器，本机没有时以 CI 的结果为准。只改动 Markdown、`docs/` 或 `assets/` 的提交不触发。同一分支的新提交会取消仍在运行的旧任务。macOS 和 Windows 上的测试只在发布时运行，见“发布”一节。

测试覆盖：

- 各服务（Codex、Claude、Antigravity、Kimi、Grok）的主动额度解析、被动响应头解析和窗口周期，窗口种类判断，以及 Kimi 的接口域名选择；
- 网络出口选择，包括无效 `proxy_url` 不退回直连，以及代理连接池的数量上限和地址归一；
- 点火时刻表（含夏令时）、发送时间和保持期、滑动占位判断、错误分类和失败保护；
- 候选模型顺序、指定模型与额度组的归属检查和模型列表读取；
- 点火请求无输出 token 上限、Claude/Responses SSE 分片和宿主 Chat JSON chunk 解析、首次可见输出计时、阻塞读取期间关闭上游、自然结束及真实错误与 deadline 同时就绪时的确定性终止仲裁、取消/停止/watchdog panic 的所有权和关闭错误优先级、单次关闭及 watchdog 退出、主动断流不换模型且仍须确认窗口，以及日志中的 Unicode 截断、宿主 usage 来源、转换后补零或缺少推理细分时的保守完整性标记、Claude/Codex 原生最终 usage 和敏感字段过滤；
- 额度提醒、按窗口的恢复通知和多个提前时间的重置前提醒、隐藏的额度组不推送、套餐变化后重新记录基线并保留已发送的重置提醒、Bark 请求格式，通知中日期时间的格式（带星期），以及 Did Codex Reset 和 Agy Reset 的去重、过滤和排期时间，判断排期更新用的内容不带星期；
- 重置记录的分页、缓存、查询限额、限流等待、停用和停止时的处理，以及不使用上游网址；
- webhook 的占位符转义、内置请求体、`success_json`、设置检查和错误中的密钥隐藏，多渠道发送时只要一个渠道成功就算送达，以及没有渠道时关闭推送、只有无效的 webhook 时按失败重试；
- 引擎：账号后缀和名称、被动数据跳过规则、被动数据不新增窗口、早于当前读数的被动数据被丢弃且不重复提醒、重置前后的查询、点火确认、换模型重试、Kimi 别名账号的识别、Kimi 和 Grok 不点火、暂停通知、历史采样、历史接口的窗口筛选、分段长度和范围开始前的最后一个样本、状态接口的服务列表和新版本、打开页面时的新版本检查及其 1 分钟限流和不等待进行中的读取，账号套餐的识别和每天一次的 Claude 账号资料请求，以及额度窗口增减后（包括重启后）重读套餐、读取失败时暂缓额度提醒（从未读到套餐的账号不暂缓）、连续失败 1 小时后恢复额度提醒并在 15 分钟后再读套餐、套餐变化的通知及其重试、通知在 1 小时后放弃和送达前变回原套餐时取消、不受影响的其他账号；
- 版本号比较，以及读取最新 Release 时的成功、限流、无效响应和非数字标签；
- 配置中 `account_weights` 的校验，Codex、Claude 和 Antigravity 的套餐名称和默认权重；
- 插件 RPC：注册、管理接口、页面、状态中不含密钥；
- 错误文字在日志、事件、状态文件、管理接口、MCP 和推送各出口的脱敏，JSON 正文脱敏后仍能解析，以及 Bark 和 webhook 不显示服务端回显的密钥；
- MCP 批次的总时限和并发名额；
- 账号从凭证列表消失满 40 天后清理状态；
- 状态文件读不出或损坏时的处理、历史写入失败后的重试，以及跳过不完整的历史行；
- 实例锁互斥，后台循环崩溃时保存状态、之后重新取得实例锁并继续运行，拿到实例锁之后才读取状态文件，以及从 CPA 配置读取插件目录；
- 页面：图表的缺数据估算、参考线和延长线，设置保存，时区换算，事件列表，触摸读数，重置记录的合并、分页和局部失败，以及页面加载和连接中断的提示。

## 构建

本地有 Docker 时，在当前 Docker 主机的 CPU 架构上构建：

```bash
sh scripts/build.sh 0.1.0
```

产物为 `dist/lamplighter-v0.1.0.so`。文件名中的 `-v<版本>` 让 CPA 识别插件 ID（`lamplighter`）和版本。

## 发布

推送 `v*` 标签后，GitHub Actions（`.github/workflows/release.yml`）：

1. 在每个构建环境中先运行测试：Linux 的两个任务检查 gofmt、运行 vet 和测试；macOS 和 Windows 的任务运行 vet、测试和 `node --check`（Linux 构建所用的容器中没有 Node.js）；
2. 用 `scripts/ci-build.sh` 构建五个平台：Linux amd64 和 arm64 分别在 `ubuntu-latest` 和 `ubuntu-24.04-arm` 上的 `golang:1.26-bookworm` 容器中构建；macOS amd64 和 arm64 在 `macos-latest`（arm64）上的同一个任务中构建，amd64 由 clang 交叉编译；Windows amd64 在 `windows-latest` 上构建；
3. 每个平台打包为 `lamplighter_<版本>_<系统>_<架构>.zip`，zip 根目录只有 `lamplighter-v<版本>.<so|dylib|dll>`；
4. 创建草稿 GitHub Release，附带五个 zip 和 `sha256sum` 格式的 `checksums.txt`，说明为自动生成的提交列表。

草稿不公开，CPA 插件商店也读不到。把说明换成面向使用者的发布说明后再发布草稿，这样 release 公开时说明已是定稿。

CPA 插件商店从最新的 Release 安装插件：它按上面的名称查找 zip 和 `checksums.txt`，安装前校验 SHA-256。商店要求每个版本都提供这五个平台，缺少任何一个都无法上架。

版本号来自标签（`v0.1.0` 对应 `0.1.0`），通过 `-ldflags "-X main.version=..."` 写入插件，并显示在管理中心和页面上。

在 Actions 页面手动运行 `release` 时只测试和构建，上传 Actions 产物（未打包的动态库），不创建 Release，版本号为 `0.0.0-dev.<提交前 7 位>`。

## 修改约定

- 修改宿主回调、RPC 字段或注册内容前，对照 CPA 源码中的 `sdk/pluginabi`、`sdk/pluginapi` 和 `internal/pluginhost`。`go.mod` 中的 CPA 版本与线上最低支持版本保持一致。
- 升级 `go.mod` 中的 CPA 版本时，对照 CPA 的 `internal/runtime/executor` 更新 `internal/providers` 中 Codex 和 Claude 的 User-Agent 常量。插件无法在运行时读取 CPA 编译进去的常量。
- 修改额度请求的地址或请求头时，对照 CPA 管理中心的 `src/utils/quota/constants.ts`，并更新 [架构文档](./architecture.md) 中的表格。
- 修改轮询、跳过规则、点火时间或失败保护时，同步更新测试、架构文档和[配置文档](./configuration.md)；改动影响 README 中写到的行为时，同步更新 README。
- 后台循环中的 goroutine 必须有 `recover`，取消监视器必须在调用结束前退出。HTTP 请求设置超时；模型启动阶段的取消能力受 CPA SDK 限制，见[流式执行与取消](./architecture.md#流式执行与取消)，不能用遗留后台请求的超时返回替代真实取消。
- 修改页面时保持 HTML、CSS、JS 分文件；文字插入 DOM 时使用 `textContent`。新增或修改页面文字时，同时修改 `page.js` 中 `I18N` 的中文和英文词条；新增或修改推送文字时，同时修改 `internal/notify/text.go` 的两列。增加一种语言时，两处各加一份。图表颜色只表示剩余额度的高低，使用与额度条相同的三档变量。
- README（中英文同步）只写使用者需要知道、在页面上又看不出来的内容：功能、安装、要在页面外完成的配置（反向代理、MCP 客户端、webhook 写法）、影响使用的行为和限制，以及风险。工作原理和打开页面就能看到的内容不写进 README。配置项写进 [配置文档](./configuration.md)（只有中文），实现细节写进 [架构文档](./architecture.md)。

## 真实环境验证

点火会发送真实模型请求并开始新的 5 小时窗口。在生产 CPA 上首次部署时，先把 `ignition.enabled` 设为 `false`，确认额度、被动数据、页面和通知正常后再开启。
