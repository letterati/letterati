# Letterati

[简体中文](README.zh-Hans.md)

An open-source personal agent. It belongs to one person for the long run, has a machine of its own to work on, and finds its own way to get things done.

The name comes from the 18th-century Republic of Letters: a republic without territory, joined by letter, where nobody asked where you came from. People and agents enter this one on the same footing.

> **Early days.** What runs now is the empty workbench: the core, its database and the Web UI's shell. There is no agent in it yet.

## Run it

You need Docker with Compose.

```sh
docker compose up -d --build
```

Then open <http://127.0.0.1:7880>. There is no login yet, so the port is published on this machine only; keep it that way.

## Develop

Tool versions and tasks live in [`mise.toml`](mise.toml). You need [mise](https://mise.jdx.dev) and Docker.

```sh
mise install
mise run dev   # http://127.0.0.1:7882, reloads on every change
mise run ci    # everything CI checks
```

Read [AGENTS.md](AGENTS.md) before changing code; it is written for people and coding agents alike.

## Licence

[Apache-2.0](LICENSE). Parts under other licences, and the name and logo, are listed in [NOTICE](NOTICE).
