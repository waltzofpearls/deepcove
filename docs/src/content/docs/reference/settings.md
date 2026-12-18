---
title: Settings
description: The Settings page, and the settings each machine keeps.
---

## The Settings page

Click **Settings** in the dashboard.

| Section                        | What you set                                                              |
| ------------------------------ | ------------------------------------------------------------------------- |
| Appearance                     | Light, dark, or the same as your system                                   |
| Dashboard                      | Cards or a list, and how often it refreshes                               |
| Access from your other devices | Signs this machine in to Tailscale, so your other devices can reach it    |
| About                          | The command to update deepcove                                            |
| API keys                       | Per machine: one key for each model provider, such as Anthropic or OpenAI |
| Claude Code login, Codex login | Per machine: who it's logged in as, and what new sessions use             |
| LLM proxy                      | Per machine: a URL and headers to send the agents' requests through       |

## Settings each machine keeps

A few settings live in a file on each machine. Set them with `deepcove config`, then restart deepcove:

```sh
deepcove config set LOG_LEVEL=debug
deepcove service restart
```

| Setting                    | What it does                                                             |
| -------------------------- | ------------------------------------------------------------------------ |
| `ADDR`                     | Where the dashboard listens. `127.0.0.1:9000` by default                 |
| `LOG_LEVEL`                | How much goes in the log: `debug`, `info`, `warn` or `error`             |
| `DEEPCOVE_DEFAULT_RUNTIME` | Where new sessions run by default: `applevf`, `cloudhv` or `sandboxless` |

The file is `env` in deepcove's data folder: `~/Library/Application Support/deepcove` on macOS, and
`~/.config/deepcove` on Linux. Only you can read it. A variable you export in your shell wins over the
file.

## How keys and logins are kept

API keys, shared logins and the LLM proxy's headers are encrypted in deepcove's database. The key that
opens them is the file `secret-key` in the data folder, so a copy of the database alone gives none of them
away. To move deepcove to another machine, copy the whole data folder.

This does not protect them from a program that runs as you, such as a session with no isolation. It can
read both files.

If you saved a key or logged in with a version that did not encrypt them yet, the database file can still
hold the old bytes. Stop deepcove and run `deepcove db rebuild` once to remove them.
