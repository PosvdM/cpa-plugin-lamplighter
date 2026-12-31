# 配置

所有配置都写在 CPA `config.yaml` 的 `plugins.configs.lamplighter` 下，也可以通过管理页面顶部的“额度 | 设置”切换到“设置”视图修改。配置修改后插件自动应用，不需要重启。

## 页面保存

开关和勾选框点击后自动保存，文本和数字在离开输入框或按回车时自动保存。保存结果集中显示在区块标题右侧；“高级”按各分组的标题分别显示。三档提醒阈值一起保存，必须满足从高到低的顺序，可以相等。保存成功后显示“已保存，等待生效”，插件确认后显示“已生效”；15 秒内未确认则显示“未确认生效”。状态请求挂起不会延长等待，晚到的确认也不会改变这次等待的结果。

没有失败时，标题显示该区块最近一次保存的进度；保存失败时优先显示字段名和失败原因，并将失败的控件标红，输入草稿保留。其他项保存成功不会覆盖这项失败；该项重新保存成功后才清除。多项失败时显示最近一条，并注明其余失败数量。窄屏只显示“保存失败”和失败数量，隐藏字段名及原因，避免长文字挤占标题。编辑会撤销旧请求对该项提示的更新权，较早的响应和确认不会覆盖后续修改；未解决的失败提示仍然保留。MCP 设置还会显示接口未启动的原因。

## 配置项

| 配置项 | 默认值 | 说明 |
| --- | --- | --- |
| `bark_url` | 空 | Bark 推送地址，写到 device key 为止；为空时不通过 Bark 推送 |
| `bark_group` | `CPA` | Bark 通知分组 |
| `bark_icon` | Lamplighter 图标 | 通知图标 |
| `webhook` | 空 | 通用 webhook，见 [Webhook](#webhook) |
| `notice_threshold` | `50` | 第一档提醒阈值（剩余百分比） |
| `low_threshold` | `20` | 第二档提醒阈值 |
| `critical_threshold` | `10` | 第三档提醒阈值 |
| `recovery_notify` | 5 小时 `after_critical`，7 天 `all` | 额度恢复时通知，见[恢复通知和重置前提醒](#恢复通知和重置前提醒) |
| `reset_reminder` | 5 小时 `off`，7 天 `has_remaining` | 重置前提醒，见[恢复通知和重置前提醒](#恢复通知和重置前提醒) |
| `reset_reminder_hours` | 5 小时 `[1]`，7 天 `[24]` | 重置前提醒提前多少小时，见[恢复通知和重置前提醒](#恢复通知和重置前提醒) |
| `timezone` | 空 | 显示时间和点火时刻使用的时区，如 `Asia/Shanghai`；为空时跟随 CPA 服务器的时区（官方 Docker 镜像由 `TZ` 设置） |
| `timezone_offset_hours` | 空 | 固定的 UTC 偏移，例如 `8`；只在 `timezone` 为空时使用。这是旧版本的写法，在管理页面保存任何设置时会被删除；需要固定时区时用 `timezone` |
| `poll_interval_seconds` | `300` | 主动查询间隔，最小 60 |
| `request_timeout_seconds` | `20` | 额度查询、通知等 HTTP 请求的超时；不限制点火模型的启动或首输出等待 |
| `passive_skip_seconds` | `60` | 每轮计划查询前多少秒内有被动数据时，跳过这一轮对该账号的主动查询；`0` 表示不跳过 |
| `passive_skip_max_minutes` | `30` | 同一账号最多连续跳过多少分钟 |
| `models_api_key` | 空 | 读取模型列表用的 CPA API key；未设置时自动点火无法选择模型。不能使用管理密钥；在页面上修改时，管理密钥和 CPA 不接受的 key 不会保存，页面会提示原因 |
| `cpa_base_url` | `http://127.0.0.1:8317` | 插件访问 CPA 自身的地址；CPA 改了端口或开启 TLS 时需要同步修改 |
| `history_retention_days` | `40` | 额度历史保留天数 |
| `remember_chart_filters` | `false` | 页面上为“记住额度窗口、时间范围和排序”：管理页面在当前浏览器中记住“额度变化”上次选择的额度窗口、时间范围和排序；关闭时每次打开页面都使用默认选择 |
| `remember_chart_expanded` | `false` | 页面上为“记住展开的分组”：管理页面在当前浏览器中记住“额度变化”中展开的多账号分组，5 小时和 7 天额度共用一套；关闭时每次打开页面分组都是收起的 |
| `hidden_groups` | 空 | 隐藏的额度组，元素为“服务\|额度组名”，如 `["claude\|Fable"]`；在“服务”区的“显示的额度组”中设置，对这个服务的所有账号生效。隐藏的额度组不在账号卡片和图表中显示，也不推送额度下降、耗尽、恢复和重置前提醒，插件照常查询和记录它的额度，点火不受影响 |
| `account_weights` | 空 | 多账号合计中各账号的权重，键为凭证文件名，值为大于 0 的数字；未设置的账号使用套餐的默认权重，见[架构文档](./architecture.md#套餐) |
| `account_order` | 空 | 账号顺序，按凭证文件名排列；未列出的账号按默认顺序排在后面，不存在的条目忽略 |
| `mcp_enabled` | `false` | 启用独立 MCP 服务，见 [MCP](#mcp) |
| `mcp_listen` | `127.0.0.1:8318` | MCP 监听地址 |
| `mcp_key` | 空 | MCP 专用 Bearer 密钥；为空时不启动监听 |
| `config_token` | 空 | 页面每次保存时生成的配置确认令牌，通常无需手动设置；确认机制见[架构文档](./architecture.md#与-cpa-的接口) |
| `data_dir` | 插件目录下的 `data/lamplighter` | 状态和历史目录 |

提醒阈值按 `100 ≥ notice_threshold ≥ low_threshold ≥ critical_threshold ≥ 0` 规整，后两档不能高于前一档；规整后的值生效，并写入日志。

`bark_url` 和 `webhook.url` 都为空时通知关闭：不发送任何通知，也不在事件中记录推送失败。之后再填上地址，关闭期间的额度提醒不会补发；还没过期的重置信号会照常推送。

## 恢复通知和重置前提醒

恢复通知和重置前提醒按窗口分别设置，`five_hour` 对应 5 小时窗口，`seven_day` 对应 7 天窗口，例如 `reset_reminder_hours: {five_hour: [1], seven_day: [24, 10]}`：

| 配置项 | 取值 | 说明 |
| --- | --- | --- |
| `recovery_notify` | `off`、`all`、`after_critical` | `all`：窗口每次重置都通知；`after_critical`：一个周期内剩余降到 `critical_threshold` 及以下后，在下一次重置时通知一次，`critical_threshold` 为 0 时只在用完后通知。阈值按发送（或推送失败后重试）时的设置判断。旧的取值 `after_exhausted` 按 `after_critical` 读取，不需要修改配置 |
| `reset_reminder` | `off`、`all`、`has_remaining` | `all`：每个提前时间都提醒；`has_remaining`：只在提醒时剩余高于 `critical_threshold` 才提醒 |
| `reset_reminder_hours` | 小时数的数组，可为小数 | 在重置前多少小时提醒。5 小时窗口取 0.5～4.5，7 天窗口取 1～167，超出范围的值按最近的边界处理；重复的值合并，每个窗口最多 3 个，多于 3 个时取最大的 3 个；空数组使用默认值 |

重置前提醒每个重置周期每个提前时间最多发一次。例如 7 天窗口设为 `[24, 10]` 时，通常在重置前 24 小时和 10 小时各提醒一次。提醒在越过提前时间之后的第一次查询时发出，所以通常最多晚一个查询间隔。一次查询越过多个提前时间时只发一条，例如插件停止了一段时间，或者新加的提前时间已经过了。第一次读到某个窗口时不提醒。在“设置”视图中，多个值用逗号分隔，如 `24, 10`。

恢复通知的第一行是上一周期结束时的剩余额度。这个值来自重置前 30 秒的那次主动查询，最后 30 秒内的用量不计入。找不到重置前 15 分钟内的读数时不显示这一行。上一周期从没用过（重置前仍是 100%）时不通知。既不是 5 小时也不是 7 天的窗口，曾在距离重置超过 1 天时出现过的按 7 天窗口处理，其余按 5 小时窗口处理。

`notify_recovery` 和 `notify_reset_reminders` 为 `true` 时等同于对应配置的两个窗口都设为 `all`，为 `false` 时都设为 `off`，只在没有写 `recovery_notify` 或 `reset_reminder` 时生效；在管理页面修改对应的通知设置后会换成新的写法。

## 自动点火

点火相关设置在 `ignition` 下：

| 配置项 | 默认值 | 说明 |
| --- | --- | --- |
| `enabled` | `true` | 是否自动点火 |
| `start_hour` | `7` | 每天第一次点火的时刻（时）；之后每 5 小时一次 |
| `end_hour` | `22` | 最后一次点火不晚于这个时刻（时）；不晚于 `start_hour` 时指第二天 |
| `grace_seconds` | `3` | 点火请求在时刻之后延迟多少秒发出；窗口的重置加这个延迟不晚于时刻之后 9 分钟时，在重置之后延迟这么多秒。最大 `300`，更大的值按 `300` 处理 |
| `failure_retry_seconds` | `300` | 临时错误后第一次重试的等待时间，`60`～`86400` |
| `failure_backoff_multiplier` | `3` | 每次重试等待时间的倍数 |
| `max_transient_failures` | `3` | 连续失败达到这个次数后暂停到下一个时刻；之后每次失败都暂停到下一个时刻，直到成功 |
| `post_success_hold_seconds` | `60` | 点火成功后至少等待多久才可能再次点火，`15`～`86400` |

默认设置下每天在 07:00、12:00、17:00、22:00 向每个点火目标发一次请求，不管 5 小时窗口是否在计时：窗口已在计时时，请求不改变它的重置时间。“设置”视图的“自动点火”区按填写的值列出点火时刻。

- **时刻**：按 `timezone` 的本地钟点计算，从 `start_hour` 起每 5 小时一个，不超过 `end_hour`。夏令时跳过的钟点当天没有这个时刻，不顺延，也不改变当天其他时刻。
- **发送时间**：请求只在时刻之后 10 分钟内发出，计划的发送时间不晚于时刻之后 9 分钟。重置加 `grace_seconds` 晚于这个时间时不等这个重置，在时刻加 `grace_seconds` 发出，但 5 小时额度已用完时跳过这个时刻，不发请求也不推送。一个时刻成功一次就结束，错过的时刻不补点。
- **失败**：重试和暂停只按时间到期，或在这个目标点火成功（包括“立即点火”）后结束。除凭证失效和账号停用外，任何失败最多让目标跳过到下一个时刻。重试晚于时刻之后 9 分钟时，这个目标等到下一个时刻再试。一段连续失败只在第一次暂停时推送通知，成功后重新计。

旧配置中的 `end_grace_minutes` 不起作用，读取时忽略。点火时间、模型选择和失败保护的完整规则见[架构文档](./architecture.md#点火)。

## 服务

各服务的设置在 `providers` 下，键名为 `codex`、`claude`、`antigravity`、`kimi`、`xai`（Grok）。CPA 中 Kimi 账号的服务名也可能是 `kimi-ai` 等写法，配置中写哪一种都按 `kimi` 处理。Kimi 和 Grok 不支持点火，`ignite` 对它们不起作用：

| 配置项 | 说明 |
| --- | --- |
| `monitor` | 是否监控；关闭后这个服务也不点火。开关变化后插件立即开始一轮查询 |
| `ignite` | 是否自动点火 |
| `model` | 指定点火模型，留空时自动选择；必须出现在 CPA 的模型列表中 |
| `groups` | 仅 Antigravity：允许点火的额度组，默认 `["Gemini"]`；空数组 `[]` 表示一个都不点，省略时使用默认值 |
| `models` | 仅 Antigravity：按额度组指定模型，例如 `{"Gemini": "gemini-3.5-flash-lite"}`，优先于 `model` |

Antigravity 的 `model` 作用于所有未在 `models` 中单独指定模型的额度组。指定的模型不能属于另一个额度组，即使暂时读不到 CPA 的模型列表也一样；名称看不出系列的别名不受此限制。若同时启用 Gemini 和 Claude / GPT 两组，建议留空 `model`，按需在 `models` 中分组指定。

## 重置信号转发

`codex_reset_updates` 控制 [Did Codex Reset](https://didcodexreset.com/zh.html)（Codex）的转发，`agy_reset_updates` 控制 [Agy Reset](https://agyreset.com/zh)（Antigravity）的转发。开关只控制后台转发。打开额度页时，即使两个开关都关闭，插件也会向两个站点查询[重置排期和历史记录](./architecture.md#重置排期和历史记录)。两者互不影响，配置项相同：

| 配置项 | 默认值 | 说明 |
| --- | --- | --- |
| `enabled` | `false` | 是否转发 |
| `poll_seconds` | `300` | 查询间隔，最小 300 |
| `notify_current_pending` | `true` | 第一次开启时推送当前尚未生效的排期 |

只转发尚未到期的排期和 48 小时内的完成记录；同一次排期有多条帖子时，只在时间或置信度变化时作为排期更新再推送，套餐范围或模型不同的帖子视为另一次排期。排期时间按插件时区显示，只给出日期的排期显示为时间段。转发只发送通知，不影响额度查询和点火。两个网站都是第三方监测站，信号不代表 OpenAI 或 Google 官方确认，也不代表自己的账号已经重置。

## MCP

```yaml
mcp_enabled: true
mcp_listen: "127.0.0.1:8318"
mcp_key: "<MCP 专用密钥>"
```

在“设置”视图中开启 MCP 时，如果没有密钥，页面在同一次保存中生成密钥；也可以单独生成新密钥。手动配置时，密钥应使用密码学随机数生成器生成，例如 32 字节随机数的 base64url 编码加上 `llmcp_` 前缀。密钥留空时不启动服务，管理状态显示原因。开关、监听地址和密钥修改后自动应用。客户端连接和反向代理见 [README](../README.md#mcp)。

## Webhook

`webhook` 下的配置项：

| 配置项 | 默认值 | 说明 |
| --- | --- | --- |
| `url` | 空 | 请求地址；为空时不启用 |
| `method` | `POST` | `GET`、`POST` 或 `PUT` |
| `headers` | 空 | 请求头，例如 `Authorization: Bearer <token>` |
| `body` | 空 | 请求体；为空时发送内置的 JSON 消息。`GET` 请求不能设置 |
| `success_json` | 空 | 成功条件：JSON 响应中这些顶层字段必须等于给定的值，例如 `code: 0`；为空时只要求 HTTP 状态码为 2xx |

地址、请求头和请求体中可用的占位符和常见服务的写法见 [README](../README.md#webhook)。其中两个占位符的全部取值：

- `{{priority}}`：额度降到第三档或耗尽、套餐变化、点火暂停、凭证失效、账号停用、被限流、CPA 冷却未解除时为 `high`，其余为 `normal`。
- `{{kind}}`：`quota` 额度下降、`recovery` 额度恢复、`reminder` 重置提醒、`plan` 套餐变化、`cooldown` CPA 冷却未解除、`circuit` 点火暂停、`credential` 凭证失效、`suspended` 账号已停用、`rate_limited` 被限流、`credential_ok` 凭证已恢复、`codex_reset` Did Codex Reset、`agy_reset` Agy Reset、`test` 测试推送。

占位符按所在位置自动转义：地址中做 URL 编码；JSON 请求体中做 JSON 字符串转义，所以要写在引号里；表单请求体中做表单编码；请求头中把换行换成空格。没有设置 `Content-Type` 请求头时，请求体是 JSON（占位符写在引号里）就按 JSON 发送，否则按纯文本发送。

自定义请求体只有在内容为 JSON 对象或数组且按 JSON 类型发送时，测试结果和错误信息才显示脱敏后的响应片段。表单和纯文本可能包含服务端原样返回的密钥，因此不显示响应正文。`success_json` 仍然生效。

不写 `body` 时发送的 JSON：

```json
{"source":"lamplighter","kind":"quota","title":"🔴 GPT#rk · 5h 8% | 03h","body":"5h：8% | 03h | 10/10 周六 19:00\n7d：60% | 04d | 10/14 周三 09:00","text":"…","url":"","priority":"high","label":"GPT#rk","time":"2026-10-10T16:00:00+08:00"}
```

推送只跟随同一主机的重定向；重定向到其他主机，或从 HTTPS 重定向到 HTTP 时推送失败，所以地址要填写最终的地址。

webhook 设置有误（例如占位符拼错）时，webhook 不启用，管理页面顶部显示原因，其他设置照常生效。

## 完整示例

```yaml
plugins:
  configs:
    lamplighter:
      enabled: true
      bark_url: "https://api.day.app/你的device_key"
      models_api_key: "给 Lamplighter 新建的 key"
      ignition:
        enabled: true
        start_hour: 7
        end_hour: 22
      providers:
        codex:
          ignite: true
        claude:
          ignite: true
        antigravity:
          ignite: true
          groups: ["Gemini"]
      codex_reset_updates:
        enabled: true
      agy_reset_updates:
        enabled: true
```
