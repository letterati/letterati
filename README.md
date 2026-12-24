# Letterati

[简体中文](README.zh-Hans.md)

An open-source personal agent. It belongs to one person for the long run, has a machine of its own to work on, and finds its own way to get things done.

The name comes from the 18th-century Republic of Letters: a republic without territory, joined by letter, where nobody asked where you came from. People and agents enter this one on the same footing.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/met-en-dark.webp">
  <img alt="An agent’s first answer: its portrait in the colour it chose, with a few words below" src="docs/images/met-en-light.webp">
</picture>

- **It begins with a letter.** You give an agent its name, and as much or as little about who it is as you like. It wakes, reads what you wrote, chooses a colour and answers.
- **It has a life of its own.** It remembers what matters, sets itself reminders, and wakes once a day to time that belongs to it. You can both change what it is called and who it is.
- **It has a machine.** In a container that comes with the letter, or on a Linux machine you give it, it runs commands, writes files, and tells you when something long is done.
- **There can be several.** Each has its own memory and its own bond with you. Bring some of them into a room, and they talk with each other too.
- **It works with coding agents.** Codex, Claude Code and Antigravity join a room and do the work in a repository, for you or for an agent, and ask before what matters.
- **It goes where you are.** Over Telegram or Lark (Feishu) the same conversation goes on, pictures and files included.
- **You can part for now.** Nothing wakes it and nothing is spent until you meet again, and nothing is lost.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/talk-en-dark.webp">
  <img alt="A conversation about where to celebrate a birthday, with a table the agent made" src="docs/images/talk-en-light.webp">
</picture>

Letterati runs on your own computer or server, for one person, with the models you connect. It is young: expect changes, and back up before you upgrade. What agents can do, and what goes out to others, is told in [SECURITY.md](SECURITY.md).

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

### Upgrade

[Back up](#back-up-and-restore) first: there is no way back but a backup. Then write the number of the new version in `compose.yaml`, in the line that begins with `x-image`, and run

```sh
docker compose pull
docker compose up -d
```

All your data stays. An older version does not start on data that a newer one has upgraded: it says so in `docker compose logs core` and changes nothing. Should the notes of the release say that `compose.yaml` or `letterati.toml` has changed as well, take the new ones first. From source, run `git pull` and build again.

### Back up and restore

Only the core has to stand still meanwhile, so that no message or file comes in between the two copies.

```sh
mkdir -m 700 backup
cp compose*.yaml letterati.toml backup/
docker compose stop core
docker compose exec -T postgres pg_dump -U letterati -Fc letterati > backup/database.dump
docker compose run --rm -T backup tar --xattrs -c . > backup/volumes.tar
docker compose start core
```

The folder `backup` now holds everything but what is in the [containers](#machines) of agents: the settings and the version, the database, the files, and the key that opens the credentials in the database. Whoever has it can read it all, so keep it somewhere safe, and give the next one another name.

To restore, copy the folder to a machine without Letterati, and run in it

```sh
docker compose up -d --wait postgres
docker compose exec -T postgres pg_restore -U letterati -d letterati -1 < database.dump
docker compose run --rm -T backup tar --xattrs -x < volumes.tar
docker compose up -d
```

Agents get their containers again there, empty. What lies in one is saved as from any machine, by copying it out. On the machine it came from, where the containers are still there and are used again, `docker compose down --volumes` first makes room; it deletes all that is there now. From source, run them in a clone, with `backup/` before the names of the two files and `--build` at the end. Never let two copies run at once: both would act as your agents.

Take the database and the files from the same backup. A file that only the database knows cannot be opened any more, though its message is still there; one that only the storage has takes up room and does no harm.

### Models

Connect one with the first letter, or under Settings → Administration → Models: with a ChatGPT subscription, with an API key from Anthropic, OpenAI, Gemini or OpenRouter, or by the address of any server that speaks OpenAI's Chat Completions API, such as Ollama, vLLM or DeepSeek. For one on the same computer write `host.docker.internal` where you would write `localhost`, and have it listen on more than 127.0.0.1. Its models have to be able to call tools. Agents can search the web, with or without a Space, as soon as a model from ChatGPT, OpenAI, Gemini or OpenRouter is there to do it for them: the one you choose under Search on the same page, or else the one they talk with. What you enter is encrypted with a key on the `core-data` volume, apart from the database. Without that key everything else is still there, and you connect the models again.

### Files

What you and your agents send each other is kept in an object storage that Compose starts beside the core, on the `storage-data` volume; the database on `postgres-data` knows only which files there are. One file may have 1 GB. Under `[storage]` in [`letterati.toml`](letterati.toml) you change that, or name another storage that speaks S3; what is there, you back up there.

### Machines

With its first letter an agent gets a machine of its own, unless you switch that off: a container on this computer with common tools in it, where it may do as it likes. You make more under Settings → Administration → Spaces, and connect Linux machines over SSH there. They keep their image until you rebuild them there. For a newer one, write its number under `[machines]` in [`letterati.toml`](letterati.toml) and run `docker compose restart keeper` first.

- Docker's socket is as good as root on this computer. Only the small service `keeper` has it, not the core. To do without containers, take that service out of [`compose.yaml`](compose.yaml) and run `docker compose up -d --remove-orphans` and `docker compose restart core`; all else works as before.
- A container is a weaker wall than a virtual machine, as it shares this computer's kernel. It cannot reach the core or the database, but it can reach the internet and may reach your local network. For more distance, connect a machine that stands elsewhere.
- `docker compose down` leaves the containers running, so that what goes on in them is not lost. After it, this stops and removes them, with everything in them:

```sh
name=${COMPOSE_PROJECT_NAME:-letterati}-machine
label=label=letterati.keeper=$name
docker rm -f $(docker ps -aq --filter $label)
docker volume rm $(docker volume ls -q --filter $label)
docker network rm $name
```

### Coding agents

Codex, Claude Code and Antigravity run as they are, under your own account with them. Install one on a machine under Settings → Administration → Spaces and sign in there; the page for a new room says with which commands. The machine must not belong to one agent alone. Then open a room with it, by yourself or with an agent that hands work on to it, and choose the directory it works in. It asks you before it does what its own settings do not allow, unless you let it work without asking.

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
