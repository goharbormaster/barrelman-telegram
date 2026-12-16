# Telegram Barrelman

<a href="#contributors"><img src="https://img.shields.io/badge/all_contributors-0-orange.svg?style=flat-square" alt="All Contributors"></a>

Delivers HarborMaster alerts to a Telegram chat via the Bot API (`sendMessage`).

Each alert is sent as one plain message:

```text
[CRITICAL] deploy failed on edge-1
<alert body (job error, or your rendered template)>
Cluster: edge-1
Job: deploy (<job id>)
```

## Installation via HarborMaster CLI

Install this barrelman into HarborMaster from its GitHub release
(SHA-256-verified) with one command:

```bash
harbormaster barrelman install goharbormaster/barrelmen-telegram
# or by bare name via the plugin index (latest release):
harbormaster barrelman install telegram
```

Requires the `barrelmen:manage` permission on the HarborMaster server.
Afterwards the barrelman appears in the Barrelmen view — configure its
connection and routing in Settings → Barrelmen (global scope), a domain's
detail view, or a cluster's Barrelmen tab. Building from source is covered
below.

## Connection fields

| Field | Required | Description |
|---|---|---|
| `botToken` | yes | Telegram bot token from [@BotFather](https://core.telegram.org/bots#6-botfather) (`123456789:AA…`) |
| `chatId` | yes | Target chat/group/channel ID (negative for groups, e.g. `-1001234567890`) |
| `parseMode` | no | `HTML` or `MarkdownV2` — off by default (plain text). Delivery first tries your text as-is (templates may emit intentional markup); if Telegram rejects it with HTTP 400 “can't parse entities”, the plugin retries with the text escaped for the mode (MarkdownV2 reserved characters like `.` `_` `-` `(` `)` `!`, or HTML `&` `<` `>`), and finally as plain text without a parse mode, so plain-text templates (hostnames, versions, IPs) deliver correctly under `MarkdownV2` too |

## Setup

1. Create a bot with [@BotFather](https://core.telegram.org/bots#6-botfather) (`/newbot`) and copy the token.
2. Add the bot to the target group/channel (bots need permission to post; for channels, add it as an administrator). For a private chat, send the bot any message first.
3. Find the chat ID: send a message in the chat, then open
   `https://api.telegram.org/bot<TOKEN>/getUpdates` and read `result[].message.chat.id`.
4. In HarborMaster, add this barrelman to a scope (Settings → Barrelmen for the global scope, a domain detail, or a cluster's Barrelmen tab), fill in `botToken`/`chatId`, add a routing rule targeting `telegram`, and use the editor's **Send test alert** button to verify delivery.

## Example rule

```json
{
  "name": "prod-failures",
  "events": ["job.failed"],
  "minSeverity": "critical",
  "targets": ["telegram"]
}
```

## Binary

Built by `cmd/tools/buildplugins` into `plugins/barrelmen/<os>/<arch>/telegram.hbp` (+ this README as `telegram.md`) like every plugin, or upload the binary in the Barrelmen view / `harbormaster barrelman install`.

## Notes

- **Scopes are unique:** configure the bot per scope — a cluster scope can post to its own chat while the global scope posts to an ops channel. Settings never inherit between scopes.
- **Message templates:** set the reserved `template` connection key (same editor) to customize the body with a Go `text/template` over the alert fields (`.Title`, `.Severity`, `.Domain`, `.Labels.scope`, …) — see the [Barrelmen documentation](../../../docs/barrelmen.md#message-templates). With `parseMode` enabled, the rendered template is tried as-is first (valid intentional markup is preserved); the escaped/plain retries above only happen after a Telegram parse rejection.
- Requests time out after 30s; the host retries a failed delivery once.
- The token is stored write-only (redacted in API responses); scope configs are redacted the same way.


## Contributors

<!-- ALL-CONTRIBUTORS-LIST:START - Do not remove or modify this section -->
<!-- prettier-ignore-start -->
<!-- markdownlint-disable -->
<!-- markdownlint-restore -->
<!-- prettier-ignore-end -->

<!-- ALL-CONTRIBUTORS-LIST:END -->

This project follows the [all-contributors](https://github.com/all-contributors/all-contributors) specification. Contributions of any kind welcome!
