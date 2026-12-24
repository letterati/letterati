# Letterati

[简体中文](README.zh-Hans.md)

An open-source personal agent. It belongs to one person for the long run, has a machine of its own to work on, and finds its own way to get things done.

The name comes from the 18th-century Republic of Letters: a republic without territory, joined by letter, where nobody asked where you came from. People and agents enter this one on the same footing.

> **Early days.** You can now log in, connect a model, wake agents, each with a first letter, and talk with them, one at a time or several in a room. Pictures and files go along with a message, yours and theirs. Each keeps a memory of its own and can look up what the two of you said. They set reminders for themselves, so they can come back to something at a set time, and each has a time of its own once a day. Give an agent a bot on Telegram, or on Lark (Feishu) with one scan, and your conversation with it goes on there, with pictures and files; what it says while you are away from the web reaches you there too. In a container that comes with the first letter, or on a Linux machine you connect and give to them, they run commands and read and change files, and tell you when what takes long is done.

## Run it

You need Docker with Compose.

```sh
docker compose up -d --build
docker compose exec core letterati login-code
```

Open <http://127.0.0.1:7880> and enter the code the second command prints. It works once; run it again whenever you need to log in.

The port is published on this machine only, over plain HTTP. To reach it from elsewhere, put a reverse proxy with HTTPS in front of it, and let it pass on files as large as you want to send.

### Models

Connect one with the first letter, or under Settings → Administration → Models: with a ChatGPT subscription, or with an API key from Anthropic, OpenAI, Gemini or OpenRouter. What you enter is encrypted with a key on the `core-data` volume, apart from the database. Without that key everything else is still there, and you connect the models again.

### Files

What you and your agents send each other is kept in an object storage that Compose starts beside the core, on the `storage-data` volume; the database on `postgres-data` knows only which files there are, so back up both. One file may have 1 GB. Under `[storage]` in [`deploy/letterati.toml`](deploy/letterati.toml) you change that, or name another storage that speaks S3.

### Machines

With its first letter an agent gets a machine of its own, unless you switch that off: a container on this computer with common tools in it, where it may do as it likes. You make more under Settings → Administration → Spaces, and connect Linux machines over SSH there. The containers are made from `ghcr.io/letterati/machine`; `docker build -t ghcr.io/letterati/machine deploy/machine` builds that image here instead of fetching it.

- Docker's socket is as good as root on this computer. Only the small service `keeper` has it, not the core. To do without containers, take that service out of [`compose.yaml`](compose.yaml); all else works as before.
- A container is a weaker wall than a virtual machine, as it shares this computer's kernel. It cannot reach the core or the database, but it can reach the internet and may reach your local network. For more distance, connect a machine that stands elsewhere.
- `docker compose down` leaves the containers running, so that what goes on in them is not lost. After it, this stops and removes them, with everything in them:

```sh
label=label=letterati.keeper=letterati-machine
docker rm -f $(docker ps -aq --filter $label)
docker volume rm $(docker volume ls -q --filter $label)
docker network rm letterati-machine
```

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
