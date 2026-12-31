<p align="center"><img src="./assets/logo.png" alt="" width="128"></p>

# Lamplighter

[English](./README_EN.md)

> [!NOTE]
> 作者已改用 [Magpie](https://github.com/yetone/magpie)，Lamplighter 的后续开发在 Magpie 版 [PosvdM/magpie-lamplighter](https://github.com/PosvdM/magpie-lamplighter) 中进行。本仓库仍会维护，但更新可能不频繁。

> 当他点燃路灯时，就像他又创造了一颗星星，或者一朵花——《小王子》

Lamplighter（点灯人）是 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)（CPA）的原生插件。它监控 ChatGPT（Codex）、Claude、Antigravity、Kimi 和 Grok 账号的额度，通过 [Bark](https://github.com/Finb/Bark) 或通用 webhook 推送提醒，并在每天固定的点火时刻向每个账号发送一个极小的请求，让 5 小时额度窗口连续滚动。

![管理页面：各账号额度和自动点火计划](./docs/images/overview.png)

![额度变化图表：Claude 的 5 小时额度曲线，标出重置、匀速参考线和点火结果](./docs/images/chart.png)

![额度变化图表：多账号的 Claude 展开为各账号，下方为合计曲线](./docs/images/chart-accounts.png)

## 功能

- **额度监控**：定时主动查询额度，同时读取 CPA 处理真实请求时上游返回的额度信息。
- **重置**：汇总第三方监测站 [Did Codex Reset](https://didcodexreset.com/zh.html) 和 [Agy Reset](https://agyreset.com/zh) 发布的排期和历史记录。这些信号不代表你的账号已经重置。
- **通知**：通过 Bark 或 [webhook](#webhook)（飞书、ntfy、钉钉、Telegram 等）推送。剩余额度降到 50%、20%、10% 和耗尽时提醒，凭证失效、点火暂停等需要处理的问题也会提醒；可选恢复通知、重置前提醒和第三方重置信号转发。
- **[自动点火](#自动点火)**：每天在固定的时刻向每个账号发送一个最小请求，让 5 小时窗口连续滚动。
- **[MCP](#mcp)**：编码 Agent 可以通过 MCP 查询额度。

| 服务 | 监控范围 | 默认点火 |
| --- | --- | --- |
| ChatGPT / Codex | 5 小时、7 天 | 开启 |
| Claude | 5 小时、7 天，以及 Fable 等单独计算的额度 | 开启，只点 5 小时窗口 |
| Antigravity | Gemini、Claude / GPT 等额度组 | 关闭；开启后默认只点 Gemini |
| Kimi | 5 小时、7 天等窗口 | 不支持：窗口按固定时间切换 |
| Grok | 7 天 | 不支持：新周期在上一周期结束时自动开始 |

Kimi 的额度查询按 CPA 管理中心的实现编写，解析用一位用户提供的真实返回测试过，还没有在真实账号上运行过。按 API 用量计费的 Grok 账号没有额度可查，会显示错误。没有 5 小时窗口的账号（例如 ChatGPT Pro）只监控其他窗口，不点火。

## 要求

- CPA v8.0.4 或更新版本，并开启插件（`plugins.enabled: true`）。插件提供 Linux amd64/arm64、macOS amd64/arm64 和 Windows amd64 版本；macOS 版本还没有在实际运行的 CPA 上验证。
- 一个专门给 Lamplighter 用的 CPA API key。插件用它读取模型列表来选择点火模型。
- 需要通知时，一台装有 Bark 的 iPhone，或者一个能接收 webhook 的服务。

## 安装

1. 在 [Releases](https://github.com/PosvdM/cpa-plugin-lamplighter/releases) 下载与 CPA 所在系统对应的 zip：Linux 上 `uname -m` 显示 `x86_64` 时选 `linux_amd64`，显示 `aarch64` 时选 `linux_arm64`；Apple 芯片的 Mac 选 `darwin_arm64`，Intel 芯片的 Mac 选 `darwin_amd64`；Windows 选 `windows_amd64`。
2. 解压出动态库（Linux 为 `lamplighter-v<版本>.so`，macOS 为 `.dylib`，Windows 为 `.dll`），放进 CPA 插件目录下的 `<系统>/<架构>/` 子目录，例如 `plugins/linux/arm64/` 或 `plugins/windows/amd64/`。Docker 部署时，插件目录是挂载到容器 `/CLIProxyAPI/plugins` 的宿主机目录。
3. 在 CPA 的 `config.yaml` 中新增一个 API key，并启用插件：

   ```yaml
   access:
     api-keys:
       - "已有的 key"
       - "给 Lamplighter 新建的 key"
   plugins:
     enabled: true
     configs:
       lamplighter:
         enabled: true
         models_api_key: "给 Lamplighter 新建的 key"
         bark_url: "https://api.day.app/你的device_key"
   ```

4. 重启 CPA（Docker 部署时运行 `docker compose restart`）。插件在 CPA 启动约 20 秒后开始第一次查询。
5. 打开管理中心侧边栏的 **Lamplighter** 页面。如果登录管理中心时勾选了“记住密码”，页面会直接使用该密钥，否则会请你输入。

升级时，在 CPA 管理中心的插件商店中更新；手动安装的，把新版本的动态库放进同一目录，删除旧版本文件，再重启 CPA。

插件的状态和额度历史保存在插件目录下的 `data/lamplighter/`。Docker 部署时插件目录已经挂载在宿主机上，重建容器不会丢失这些数据。

## 配置

配置写在 `config.yaml` 的 `plugins.configs.lamplighter` 下，也可以在管理页面的“设置”中修改，完整配置项见[配置文档](./docs/configuration.md)。

## 自动点火

5 小时额度窗口从重置后的第一个请求开始计时，重置后没人使用时窗口不会开始。Lamplighter 按插件时区（默认跟随 CPA 服务器），默认每天在 `07:00`、`12:00`、`17:00`、`22:00` 向每个要点火的账号发一次请求，不管 5 小时窗口这时是否在计时：窗口已在计时时，这个请求不改变它的重置时间；没在计时时，它开始一个新窗口。

请求在时刻后 3 秒发出；窗口在时刻之后约 9 分钟内重置时（例如上一个时刻点出的窗口），在重置后 3 秒发出。5 小时额度已用完时，重置之前的时刻跳过，不发请求也不推送通知。时刻之后 10 分钟内没点上，就等下一个时刻，不补点。第一个时刻和最后一个时刻可以在“设置”中修改。请求经过 CPA 自己的模型执行器，并锁定到指定账号。

点火失败时，插件按错误类型重试，或把这个额度组的自动点火暂停到下一个时刻，一段连续失败只在第一次暂停时推送通知；凭证失效或账号被停用时，这个账号停止自动点火，直到重新登录、更新凭证或“立即点火”成功；只由额度查询发现、没有被点火确认的问题，额度查询成功也会解除。时间、模型选择和失败保护的细则见[架构文档](./docs/architecture.md#点火)。

同时启用 Antigravity 的 Gemini 和 Claude / GPT 两个额度组时，请留空通用模型或[按组指定模型](./docs/configuration.md#服务)。模型属于另一个额度组时，插件不会发出点火请求。Antigravity 账号解封后，怎样清除停用标记取决于发现方式：只由额度查询发现的，下一次查询成功即清除，也可以点“刷新”立即查询；点火时发现或确认过的，要点“立即点火”并成功才清除，仅刷新额度不会清除。启用自动点火并选中对应额度组后，页面才显示“立即点火”。

额度提前恢复（例如用了重置卡）而 CPA 仍按原重置时间冷却这个账号时，期间所有请求和点火都会被 CPA 拒绝。插件发现后推送提醒，需要在 CPA 管理中心手动清除这个账号的冷却。

## MCP

MCP 让编码 Agent 通过标准 Streamable HTTP 查询额度。插件独立监听 `127.0.0.1:8318`，路径为 `/mcp`，使用 MCP 专用的 Bearer 密钥；CPA 管理密钥不能用于此接口。支持协议版本 `2025-03-26` 和 `2025-06-18`，只返回 JSON，不提供 SSE。

在“设置”中开启 MCP，没有密钥时页面会同时生成。也可以在 `plugins.configs.lamplighter` 下配置，配置项说明见[配置文档](./docs/configuration.md#mcp)：

```yaml
mcp_enabled: true
mcp_listen: "127.0.0.1:8318"
mcp_key: "<MCP 专用密钥>"
```

Docker 中该地址位于 CPA 容器内；同机 Agent 可以共享网络，其他部署应通过受限容器网络连接反向代理，避免发布未加密的 MCP 端口。

### 客户端连接

同一网络命名空间中的默认地址为 `http://127.0.0.1:8318/mcp`，远程连接请替换为 HTTPS 地址。以下示例中的 `<key>` 是 MCP 专用密钥。“设置”中的 MCP 区还会生成 Claude Code、通用 JSON 和 mcp-remote（供只支持 stdio 的客户端使用）的配置，可以直接复制。

Claude Code：

```sh
claude mcp add --transport http lamplighter http://127.0.0.1:8318/mcp --header "Authorization: Bearer <key>"
```

Codex CLI（密钥通过环境变量提供）：

```sh
export LAMPLIGHTER_MCP_KEY='<key>'
codex mcp add lamplighter --url http://127.0.0.1:8318/mcp --bearer-token-env-var LAMPLIGHTER_MCP_KEY
```

### HTTPS 反向代理

不建议直接监听公网。远程使用时，保持 MCP 监听回环地址，由同机反向代理终止 TLS，并按需增加防火墙或访问白名单。代理需要保留 `Authorization` 和 `MCP-Protocol-Version` 请求头；带非本机 `Origin` 的浏览器请求会被拒绝，普通 MCP Agent 通常不发送这个头。

Nginx 示例（替换域名和证书路径）：

```nginx
server {
    listen 443 ssl;
    server_name quotas.example.com;
    ssl_certificate /etc/letsencrypt/live/quotas.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/quotas.example.com/privkey.pem;
    location = /mcp {
        proxy_pass http://127.0.0.1:8318/mcp;
        proxy_set_header Authorization $http_authorization;
        proxy_set_header MCP-Protocol-Version $http_mcp_protocol_version;
        proxy_read_timeout 190s;
    }
}
```

Caddy 示例（域名解析到代理，Caddy 自动申请 HTTPS 证书）：

```caddyfile
quotas.example.com {
    reverse_proxy /mcp 127.0.0.1:8318 {
        transport http {
            response_header_timeout 190s
        }
    }
}
```

### 工具

| 工具 | 用途 |
| --- | --- |
| `list_quotas(provider?, account?, model?)` | 当前额度、重置时间和预计耗尽时间 |
| `get_quota_history(provider?, account?, window?, range?)` | 历史额度 |
| `refresh_quotas(account?)` | 立即主动查询，全局每 60 秒最多一次 |
| `get_quota_events(since?, limit?)` | 最近的重置、耗尽、点火和凭证问题事件 |

## Webhook

除了 Bark，还可以配置一个 webhook，把通知发到飞书、ntfy、钉钉、Telegram 等服务或者自己的程序。两个渠道都配置时，每条通知同时发给两边。配置项、默认发送的 JSON、占位符的转义规则和 `{{priority}}`、`{{kind}}` 的全部取值见[配置文档](./docs/configuration.md#webhook)。

地址、请求头和请求体中可以使用占位符：

| 占位符 | 内容 |
| --- | --- |
| `{{title}}` | 通知标题 |
| `{{body}}` | 通知正文 |
| `{{text}}` | 标题和正文，中间换行 |
| `{{url}}` | 跳转链接：Did Codex Reset 和 Agy Reset 通知为历史页面，账号停用通知为 https 申诉链接，其余为空 |
| `{{priority}}` | `high` 或 `normal`；额度降到第三档或耗尽、点火暂停、凭证失效等需要尽快处理的通知为 `high` |
| `{{kind}}` | 通知类型，例如 `quota` 额度下降、`recovery` 额度恢复、`test` 测试推送 |
| `{{label}}` | 额度组，例如 `GPT#rk` 或 `GPT#主力号`；与额度组无关的通知为空 |
| `{{time}}` | 发送时间，RFC 3339 格式，使用插件时区 |

常见服务的写法如下。这些是按各服务文档整理的格式示例，没有逐一实测。

| 服务 | `url` | `body` | `success_json` |
| --- | --- | --- | --- |
| ntfy | `https://ntfy.sh/` | `{"topic":"<topic>","title":"{{title}}","message":"{{body}}"}` | 不需要 |
| 飞书 | `https://open.feishu.cn/open-apis/bot/v2/hook/<token>` | `{"msg_type":"text","content":{"text":"{{text}}"}}` | `code: 0` |
| 钉钉 | `https://oapi.dingtalk.com/robot/send?access_token=<token>` | `{"msgtype":"text","text":{"content":"{{text}}"}}` | `errcode: 0` |
| 企业微信 | `https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=<key>` | `{"msgtype":"text","text":{"content":"{{text}}"}}` | `errcode: 0` |
| Discord | `https://discord.com/api/webhooks/<id>/<token>` | `{"content":"{{text}}"}` | 不需要 |
| Slack | `https://hooks.slack.com/services/<path>` | `{"text":"{{text}}"}` | 不需要 |
| Telegram | `https://api.telegram.org/bot<token>/sendMessage` | `{"chat_id":"<chat_id>","text":"{{text}}"}` | 不需要 |

以飞书为例，在 `config.yaml` 中写成下面这样。请求体含有 `{{`，要用单引号括起来：

```yaml
plugins:
  configs:
    lamplighter:
      webhook:
        url: "https://open.feishu.cn/open-apis/bot/v2/hook/<token>"
        body: '{"msg_type":"text","content":{"text":"{{text}}"}}'
        success_json:
          code: 0
```

- 飞书、钉钉和企业微信在发送失败时也返回 HTTP 200，错误码写在响应里，所以要设置 `success_json`，否则失败的推送会被当作成功。
- 使用表单或纯文本请求体时，插件不显示响应正文，以免泄露服务端回显的密钥。仍可用 `success_json` 检查是否推送成功。
- 插件不支持飞书和钉钉机器人的“签名校验”。请在机器人的安全设置中改用“自定义关键词”或 IP 白名单；使用关键词时，把它写进请求体，例如 `"text":"Lamplighter {{text}}"`。

## 安全与风险

- 插件只在内存中读取凭证文件里的 access token 用于查询额度，不写入日志或磁盘。管理页面的数据接口需要 CPA 管理密钥，MCP 接口使用独立密钥。
- 错误文字写入日志、历史，或显示在页面、MCP 和通知中之前，邮箱只保留用户名的最后两个字符（如 `***rk`），网址去掉查询参数，类似 token 的内容换成省略号。
- 主动查询的请求地址和请求头与 CPA 管理中心额度页相同。查询与 CPA 的模型请求使用同一个代理出口；账号配置的代理无法解析时，插件跳过这次查询，不改用直连。
- 打开额度页时，插件会向 `didcodexreset.com` 和 `agyreset.com` 查询重置记录，即使两个站点的通知转发都已关闭。请求不带账号信息，不触发通知、点火或额度刷新。
- `bark_url`、`webhook`、`models_api_key` 和 `mcp_key` 以明文保存在 CPA 的 `config.yaml` 中，有管理密钥的人可以看到。
- 各服务对第三方工具使用订阅账号有不同限制。通过 CPA 使用账号、定时发送点火请求和查询额度，都可能带来账号风险，请自行判断。

## 开发

插件结构、数据流和设计约束见 [架构文档](./docs/architecture.md)，构建、测试和发布见 [开发文档](./docs/development.md)。

## 许可证

[AGPL-3.0-or-later](./LICENSE)。分发修改后的版本，或通过网络向他人提供修改后的版本时，需要按同一许可证公开源代码。
