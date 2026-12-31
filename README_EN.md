<p align="center"><img src="./assets/logo.png" alt="" width="128"></p>

# Lamplighter

[中文](./README.md)

> [!NOTE]
> The author has switched to [Magpie](https://github.com/yetone/magpie), and further development of Lamplighter happens in the Magpie version, [PosvdM/magpie-lamplighter](https://github.com/PosvdM/magpie-lamplighter). This repository is still maintained, but may be updated less often.

> When he lights his street lamp, it is as if he brought one more star to life, or one flower. — *The Little Prince*

Lamplighter is a native plugin for [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) (CPA). It monitors the quota of ChatGPT (Codex), Claude, Antigravity, Kimi and Grok accounts, sends alerts through [Bark](https://github.com/Finb/Bark) or a generic webhook, and sends every account one minimal request at fixed ignition times of the day, so that the 5-hour quota windows roll on back to back.

![Management page: quota per account and ignition plans](./docs/images/overview.png)

![Quota chart: the 5-hour Claude quota curve with resets, even-pace lines and ignition results](./docs/images/chart.png)

![Quota chart: Claude with several accounts expanded into one row each, with the total line below](./docs/images/chart-accounts.png)

## Features

- **Quota monitoring**: queries quota on a schedule and also reads the quota that upstream providers return while CPA serves real requests.
- **Resets**: upcoming schedules and past resets from the third-party monitoring sites [Did Codex Reset](https://didcodexreset.com/) and [Agy Reset](https://agyreset.com/). These reports do not confirm that your account has reset.
- **Notifications** through Bark or a [webhook](#webhook) (Feishu, ntfy, DingTalk, Telegram and others): alerts when remaining quota drops to 50%, 20%, 10% and zero, and for problems that need attention, such as an invalid credential or paused ignition; optional recovery notifications, pre-reset reminders and forwarding of third-party reset signals.
- **[Window ignition](#window-ignition)**: sends every account a minimal request at fixed times of the day, so that 5-hour windows roll on back to back.
- **[MCP](#mcp)**: coding agents can query quota over MCP.

| Service | Monitored | Ignition by default |
| --- | --- | --- |
| ChatGPT / Codex | 5-hour and 7-day windows | On |
| Claude | 5-hour and 7-day windows, plus separately counted quotas such as Fable | On, 5-hour window only |
| Antigravity | Quota groups such as Gemini and Claude / GPT | Off; when on, Gemini only by default |
| Kimi | 5-hour, 7-day and other windows | Not supported: the windows switch at fixed times |
| Grok | 7-day window | Not supported: a new period starts when the previous one ends |

Kimi quota queries follow the CPA Management Center; parsing is tested with a real response a user provided, but the requests have not run against a real account yet. Grok accounts billed by API usage have no quota to read and show an error. Accounts without a 5-hour window, such as ChatGPT Pro, are monitored for their other windows and not ignited.

## Requirements

- CPA v8.0.4 or later with plugins enabled (`plugins.enabled: true`). The plugin is built for Linux amd64/arm64, macOS amd64/arm64 and Windows amd64; the macOS builds have not been tried on a running CPA.
- A CPA API key reserved for Lamplighter. The plugin reads the model list with it to pick ignition models.
- For notifications, an iPhone with Bark or a service that accepts webhooks.

## Installation

1. Download the zip for the system CPA runs on from [Releases](https://github.com/PosvdM/cpa-plugin-lamplighter/releases): on Linux, `linux_amd64` when `uname -m` prints `x86_64` and `linux_arm64` when it prints `aarch64`; `darwin_arm64` for Apple silicon Macs, `darwin_amd64` for Intel Macs; `windows_amd64` for Windows.
2. Extract the library (`lamplighter-v<version>.so` on Linux, `.dylib` on macOS, `.dll` on Windows) into the `<os>/<arch>/` folder of the CPA plugin directory, for example `plugins/linux/arm64/` or `plugins/windows/amd64/`. In a Docker deployment the plugin directory is the host folder mounted at `/CLIProxyAPI/plugins`.
3. Add an API key to CPA's `config.yaml` and enable the plugin:

   ```yaml
   access:
     api-keys:
       - "existing key"
       - "new key for Lamplighter"
   plugins:
     enabled: true
     configs:
       lamplighter:
         enabled: true
         models_api_key: "new key for Lamplighter"
         bark_url: "https://api.day.app/your_device_key"
   ```

4. Restart CPA (`docker compose restart` in a Docker deployment). The plugin runs its first query about 20 seconds after CPA starts.
5. Open **Lamplighter** in the Management Center sidebar. If you signed in to the Management Center with "remember password", the page uses that key; otherwise it asks for one.

To upgrade, update the plugin in the plugin store of the CPA Management Center; for a manual install, put the new library in the same folder, delete the old one and restart CPA.

The plugin keeps its state and quota history in `data/lamplighter/` under the plugin directory. In a Docker deployment that directory is on the host, so recreating the container keeps the data.

## Configuration

Settings live under `plugins.configs.lamplighter` in `config.yaml` and can also be changed in the settings view of the management page; all keys are described in the [configuration reference (in Chinese)](./docs/configuration.md).

## Window ignition

A 5-hour window starts with the first request after a reset; if nobody uses the account after a reset, no window runs. Lamplighter sends each account to ignite one request at fixed times in the plugin time zone (the CPA server's by default), by default `07:00`, `12:00`, `17:00` and `22:00` each day, whether its 5-hour window is running or not: a request into a running window does not change its reset, and one without a running window starts a new one.

The request goes out 3 seconds after the time, or 3 seconds after the window's reset when it resets within about 9 minutes after the time (such as the window the previous time started). While the 5-hour quota is used up, the times before its reset are skipped, without a request or a notification. A time not ignited within 10 minutes is not made up for; the next one follows. The first and last times can be changed in the settings view. The request goes through CPA's own model executor and is pinned to one account.

When ignition fails, the plugin retries, or pauses ignition for that quota group until the next time, depending on the error; failures in a row send one notification, at the first pause. An invalid credential or a suspended account stops scheduled ignition for that account until you log in again, update the credential or a manual “Ignite now” succeeds; a problem that only quota queries found, without an ignition confirming it, also ends with a successful quota query. Timing, model selection and failure protection are detailed in the [architecture document (in Chinese)](./docs/architecture.md#点火).

If you enable both Antigravity quota groups (Gemini and Claude / GPT), leave the shared model blank or [set a model per group (in Chinese)](./docs/configuration.md#服务). The plugin sends no ignition request for a model that belongs to the other group. Once the suspension of an Antigravity account is lifted, what clears the suspended mark depends on how it was found. If only quota queries found it, the next successful query clears it; “Refresh” queries right away. If an ignition found or confirmed it, only a successful ignition clears it, for example with “Ignite now”; refreshing the quota alone does not. The page shows “Ignite now” once ignition is on and the quota group is selected.

When the quota comes back early, for example after a reset card, while CPA still cools the account down until the original reset, CPA rejects every request and ignition in between. The plugin sends a reminder; clear the account's cooldown in the CPA Management Center.

## MCP

MCP lets coding agents query quota through standard Streamable HTTP. The plugin listens on its own at `127.0.0.1:8318`, path `/mcp`, and requires a dedicated Bearer key; the CPA management key does not authenticate this endpoint. Protocol versions `2025-03-26` and `2025-06-18` are supported; responses are JSON only, without SSE.

Enable MCP in the settings view; if no key is set, the page generates one in the same save. You can also configure it under `plugins.configs.lamplighter`; the keys are described in the [configuration reference (in Chinese)](./docs/configuration.md#mcp):

```yaml
mcp_enabled: true
mcp_listen: "127.0.0.1:8318"
mcp_key: "<dedicated MCP key>"
```

In Docker, the loopback address belongs to the CPA container. A local agent can share that network namespace; other deployments should connect a reverse proxy through a restricted container network without publishing an unencrypted MCP port.

### Client connections

The default URL within the same network namespace is `http://127.0.0.1:8318/mcp`. Replace it with an HTTPS URL for remote access. `<key>` below is the dedicated MCP key. The MCP section of the settings view also builds configs for Claude Code, generic JSON and mcp-remote (for clients that only support stdio), ready to copy.

Claude Code:

```sh
claude mcp add --transport http lamplighter http://127.0.0.1:8318/mcp --header "Authorization: Bearer <key>"
```

Codex CLI, with the key provided through an environment variable:

```sh
export LAMPLIGHTER_MCP_KEY='<key>'
codex mcp add lamplighter --url http://127.0.0.1:8318/mcp --bearer-token-env-var LAMPLIGHTER_MCP_KEY
```

### HTTPS reverse proxy

Do not expose the listener directly to the public Internet. For remote use, keep MCP on loopback and terminate TLS with a reverse proxy on the same host. Add firewall restrictions or an allowlist as needed. Preserve the `Authorization` and `MCP-Protocol-Version` headers. Browser requests with a non-local `Origin` are rejected; ordinary MCP agents usually omit this header.

Nginx example; replace the domain and certificate paths:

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

Caddy example; point the domain at the proxy and let Caddy obtain the HTTPS certificate:

```caddyfile
quotas.example.com {
    reverse_proxy /mcp 127.0.0.1:8318 {
        transport http {
            response_header_timeout 190s
        }
    }
}
```

### Tools

| Tool | Purpose |
| --- | --- |
| `list_quotas(provider?, account?, model?)` | Current quota, reset times and forecast exhaustion times |
| `get_quota_history(provider?, account?, window?, range?)` | Quota history |
| `refresh_quotas(account?)` | Query quota now, at most once per 60 seconds globally |
| `get_quota_events(since?, limit?)` | Recent reset, exhaustion, ignition and credential problem events |

## Webhook

Besides Bark, you can set up one webhook to send notifications to Feishu, ntfy, DingTalk, Telegram and other services, or to your own program. With both channels set, every notification goes to both. The keys, the default JSON, how placeholders are escaped and all values of `{{priority}}` and `{{kind}}` are in the [configuration reference (in Chinese)](./docs/configuration.md#webhook).

The URL, headers and body can use placeholders:

| Placeholder | Content |
| --- | --- |
| `{{title}}` | Notification title |
| `{{body}}` | Notification body |
| `{{text}}` | Title and body, separated by a line break |
| `{{url}}` | Link: the history page for Did Codex Reset and Agy Reset notifications, the https appeal link for account suspension notices, empty otherwise |
| `{{priority}}` | `high` or `normal`; `high` for notifications that need prompt attention, such as quota at the third threshold or exhausted, paused ignition or an invalid credential |
| `{{kind}}` | Notification type, such as `quota` quota drop, `recovery` quota recovered, `test` test notification |
| `{{label}}` | Quota group, such as `GPT#rk` or `GPT#main`; empty for notifications not about a quota group |
| `{{time}}` | Time sent, in RFC 3339 format and the plugin time zone |

Settings for common services follow. They are format examples based on each service's documentation and have not all been tested.

| Service | `url` | `body` | `success_json` |
| --- | --- | --- | --- |
| ntfy | `https://ntfy.sh/` | `{"topic":"<topic>","title":"{{title}}","message":"{{body}}"}` | not needed |
| Feishu / Lark | `https://open.feishu.cn/open-apis/bot/v2/hook/<token>` | `{"msg_type":"text","content":{"text":"{{text}}"}}` | `code: 0` |
| DingTalk | `https://oapi.dingtalk.com/robot/send?access_token=<token>` | `{"msgtype":"text","text":{"content":"{{text}}"}}` | `errcode: 0` |
| WeCom | `https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=<key>` | `{"msgtype":"text","text":{"content":"{{text}}"}}` | `errcode: 0` |
| Discord | `https://discord.com/api/webhooks/<id>/<token>` | `{"content":"{{text}}"}` | not needed |
| Slack | `https://hooks.slack.com/services/<path>` | `{"text":"{{text}}"}` | not needed |
| Telegram | `https://api.telegram.org/bot<token>/sendMessage` | `{"chat_id":"<chat_id>","text":"{{text}}"}` | not needed |

For Feishu, `config.yaml` looks like this. The body contains `{{`, so put it in single quotes:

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

- Feishu, DingTalk and WeCom answer HTTP 200 when a message fails too, with the error code in the response, so set `success_json`; otherwise failed deliveries count as successful.
- For form or plain-text bodies, the plugin hides the response text to avoid exposing keys echoed by the server. It still checks `success_json` if set.
- Signature verification of Feishu and DingTalk bots is not supported. Use a custom keyword or an IP allowlist in the bot's security settings instead; with a keyword, put it in the body, such as `"text":"Lamplighter {{text}}"`.

## Security and risk

- The plugin reads the access token from the credential file into memory only to query quota, and never writes it to logs or disk. The page's data API requires the CPA management key; MCP uses its own key.
- Before an error text is written to the log or the history, or shown on the page, over MCP or in notifications, emails keep only the last two characters of the user name (such as `***rk`), URLs lose their query, and token-like strings become an ellipsis.
- Quota queries use the same URLs and headers as the quota page of the CPA Management Center, and leave through the same proxy exit as CPA's model requests. When an account's proxy cannot be parsed, the plugin skips the query instead of connecting directly.
- When you open the quota page, the plugin queries `didcodexreset.com` and `agyreset.com` for reset records, even if notification forwarding is off for both sites. These requests carry no account information and do not trigger notifications, ignition or quota refreshes.
- `bark_url`, `webhook`, `models_api_key` and `mcp_key` are stored in plain text in CPA's `config.yaml`, visible to anyone with the management key.
- Each service restricts the use of subscription accounts through third-party tools in its own way. Using accounts through CPA, sending scheduled ignition requests and querying quota may all put accounts at risk. Use it at your own discretion.

## Development

Plugin structure, data flow and design constraints are in [Architecture (in Chinese)](./docs/architecture.md); building, testing and releasing are in [Development (in Chinese)](./docs/development.md).

## License

[AGPL-3.0-or-later](./LICENSE). If you distribute a modified version, or let others use one over a network, you must publish its source code under the same license.
