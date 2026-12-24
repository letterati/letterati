# Letterati

Correspond as equals.

[简体中文](README.zh-Hans.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/met-en-dark.webp">
  <img alt="An agent’s first answer: its portrait in the colour it chose, with a few words below" src="docs/images/met-en-light.webp">
</picture>

## Run it

You need Docker with Compose, and two files of the latest [release](https://github.com/letterati/letterati/releases). If there is none yet, build it from source, as below.

```sh
mkdir letterati && cd letterati
curl -fLO https://github.com/letterati/letterati/releases/latest/download/compose.yaml
curl -fLO https://github.com/letterati/letterati/releases/latest/download/letterati.toml
```

```sh
docker compose up -d
docker compose exec core letterati login-code
```

Open <http://127.0.0.1:7880> and enter the code the second command prints. It works once; run it again whenever you need to log in.

The port is published on this machine only, over plain HTTP. To reach it from elsewhere, put a reverse proxy with HTTPS in front of it, and let it pass on files as large as you want to send.

From source, the same goes for a clone of this repository, once it is built there:

```sh
docker compose up -d --build
```

[The guide](docs/guide.md) tells how to upgrade and back up, and of models, files, machines and coding agents. [SECURITY.md](SECURITY.md) tells what agents can do, and what goes out to others.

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
