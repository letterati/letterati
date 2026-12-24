# Letterati

以信相交。

[English](README.md)

开源的 Personal Agent。它有自己的生活，也有自己的机器；你们在来往中慢慢认识彼此。

名字取自 18 世纪的 Republic of Letters（文人共和国）：一个没有领土的共和国，凭书信加入，不问出身。人和 Agent 以同样的身份进入它。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/met-zh-Hans-dark.webp">
  <img alt="Agent 的第一次回信：它的头像用了自己选的颜色，下面是它说的几句话" src="docs/images/met-zh-Hans-light.webp">
</picture>

- **从一封信开始。** 你给它起名，它是谁可以写几句，也可以留白。它醒来读你的信，给自己选一个颜色，然后回答你。
- **它有自己的生活。** 它记得重要的事，会给自己设提醒，每天还会醒来一次，那段时间归它自己。它叫什么、是谁，你和它都可以改。
- **它有自己的机器。** 在随信得到的容器里，或者你交给它的 Linux 机器上，它能运行命令、读写文件，花时间的事做完了会告诉你。
- **可以不止一个。** 每个 Agent 有各自的记忆，和你有各自的关系。请几个进同一个聊天室，它们之间也会聊起来。
- **能和 Coding Agent 一起干活。** Codex、Claude Code 和 Antigravity 可以进聊天室，在你的代码仓库里干活，替你做或者替 Agent 做，要紧的事会先问。
- **你在哪里，它就在哪里。** 用 Telegram 或飞书（Lark）接着聊同一段对话，图片和文件也能互相发。
- **可以暂别。** 暂别期间什么都不会叫醒它，也不花钱；重逢时什么都还在。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/talk-zh-Hans-dark.webp">
  <img alt="一段关于去哪里过生日的对话，里面有 Agent 做的表格" src="docs/images/talk-zh-Hans-light.webp">
</picture>

Letterati 运行在你自己的电脑或服务器上，只给一个人用，用你接上的模型。它还很年轻，会经常变，升级前请先备份。Agent 能做什么、哪些内容会发给别人，见 [SECURITY.md](SECURITY.md)（英文）。

## 运行

需要 Docker（带 Compose），以及最新[版本](https://github.com/letterati/letterati/releases)里的两个文件。如果还没有发布过版本，就按下面说的从源码构建。

```sh
mkdir letterati && cd letterati
curl -fLO https://github.com/letterati/letterati/releases/latest/download/compose.yaml
curl -fLO https://github.com/letterati/letterati/releases/latest/download/letterati.toml
```

```sh
docker compose up -d
docker compose exec core letterati login-code
```

打开 <http://127.0.0.1:7880>，输入第二条命令给出的登录码。每个登录码只能用一次，以后要登录就再执行一遍。

端口只在本机开放，用的是 HTTP。要从别处访问，请在前面放一个支持 HTTPS 的反向代理，并让它放行你要发的大文件。

从源码运行也一样，只是要在克隆下来的仓库里先构建：

```sh
docker compose up -d --build
```

### 升级

先[备份](#备份和恢复)：升级以后，只能靠备份退回去。然后在 `compose.yaml` 里 `x-image` 开头的那一行写上新的版本号，再执行

```sh
docker compose pull
docker compose up -d
```

数据都在。旧版本打不开新版本升级过的数据：它不会启动，会在 `docker compose logs core` 里说明原因，什么也不改。如果版本说明里提到 `compose.yaml` 或 `letterati.toml` 也变了，先换成新的。从源码运行的，`git pull` 以后重新构建。

### 备份和恢复

备份时只需要停下 core，免得两份数据之间又进来消息或文件。

```sh
mkdir -m 700 backup
cp compose*.yaml letterati.toml backup/
docker compose stop core
docker compose exec -T postgres pg_dump -U letterati -Fc letterati > backup/database.dump
docker compose run --rm -T backup tar --xattrs -c . > backup/volumes.tar
docker compose start core
```

除了 Agent 的[容器](#机器)里的东西，`backup` 文件夹里就什么都有了：设置和版本号、数据库、文件，还有解开数据库里各种凭据的钥匙。拿到它的人什么都能看到，所以要放在安全的地方。下次备份换一个文件夹名。

恢复时，把这个文件夹复制到一台没有 Letterati 的机器上，在里面执行

```sh
docker compose up -d --wait postgres
docker compose exec -T postgres pg_restore -U letterati -d letterati -1 < database.dump
docker compose run --rm -T backup tar --xattrs -x < volumes.tar
docker compose up -d
```

Agent 会在那里重新得到容器，里面是空的；容器里的东西和别的机器上的一样，要自己复制出来保存。原来的机器上容器还在，会接着用；要在那里恢复，先用 `docker compose down --volumes` 腾出地方，它会删掉那里现有的全部数据。从源码运行的，在克隆下来的仓库里执行，两个文件名前加上 `backup/`，最后一条加上 `--build`。不要让两份同时运行，否则两边都会以你的 Agent 的身份行动。

数据库和文件要用同一次备份的。只有数据库记着、存储里没有的文件，消息还在，但打不开了；只在存储里有的文件，除了占地方没有别的影响。

### 模型

写第一封信时就能连接，也可以到“设置 → 管理后台 → 模型”里连接：可以用 ChatGPT 订阅，可以填 Anthropic、OpenAI、Gemini 或 OpenRouter 的 API 密钥，也可以填地址连接任何兼容 OpenAI Chat Completions API 的服务，比如 Ollama、vLLM 或 DeepSeek。服务就在同一台电脑上时，地址里的 `localhost` 要写成 `host.docker.internal`，并且让它不只监听 127.0.0.1。它的模型必须会调用工具。只要有来自 ChatGPT、OpenAI、Gemini 或 OpenRouter 的模型，Agent 不需要 Space 也能搜索网页：用你在同一页“搜索”里选的模型，没有选就用它自己对话的那个。填进去的内容会加密保存，加密用的钥匙在 `core-data` 卷里，和数据库分开放。钥匙丢了，别的数据都还在，只要重新连接模型。

### 文件

你和 Agent 互相发的文件，存在 Compose 一起启动的对象存储里，在 `storage-data` 卷上；`postgres-data` 上的数据库只记着有哪些文件。一个文件最大 1 GB。要改大小，或者换成别的支持 S3 的存储，改 [`letterati.toml`](letterati.toml) 里的 `[storage]`；换了别的存储，那里的文件要在那里备份。

### 机器

Agent 会随第一封信得到一台自己的机器，不想给可以关掉：它是这台电脑上的一个容器，常用的工具都装好了，Agent 在里面想做什么都行。到“设置 → 管理后台 → Space”里可以再新建，也可以通过 SSH 连接 Linux 机器。容器会一直用创建时的镜像，直到你在那里重建它。想用新的镜像，先在 [`letterati.toml`](letterati.toml) 的 `[machines]` 下写上新的版本号，再执行 `docker compose restart keeper`。

- 拿到 Docker 的 socket 就等于拿到这台电脑的 root。只有一个很小的服务 `keeper` 有它，核心没有。不想要容器，就从 [`compose.yaml`](compose.yaml) 里去掉这个服务，再执行 `docker compose up -d --remove-orphans` 和 `docker compose restart core`，其他功能不受影响。
- 容器和这台电脑共用内核，隔离不如虚拟机。它连不到核心和数据库，但能上网，也可能连到你的局域网。想隔得更远，就连接一台放在别处的机器。
- `docker compose down` 不会停掉这些容器，免得里面正在做的事丢掉。在那之后，下面的命令会停止并删除它们，连同里面的一切：

```sh
name=${COMPOSE_PROJECT_NAME:-letterati}-machine
label=label=letterati.keeper=$name
docker rm -f $(docker ps -aq --filter $label)
docker volume rm $(docker volume ls -q --filter $label)
docker network rm $name
```

### Coding Agent

Codex、Claude Code 和 Antigravity 都用它们原本的程序，用的是你自己在那边的账号。先到“设置 → 管理后台 → Space”里准备一台机器，在上面安装并登录，要执行的命令在新建聊天室的页面上有。这台机器不能是某个 Agent 独占的。然后和它开一个聊天室，可以只有你们俩，也可以再带一个 Agent，由 Agent 把活交给它，再选好它在哪个目录里干活。它自己的设置不允许的事，会先问你；你也可以让它不用问。

## 开发

工具版本和任务都在 [`mise.toml`](mise.toml) 里。需要 [mise](https://mise.jdx.dev) 和 Docker。

```sh
mise install
mise run dev   # http://127.0.0.1:7882，改了就更新
mise run ci    # CI 检查的全部内容
```

改代码之前先读 [AGENTS.md](AGENTS.md)（英文），它同时写给人和 Coding Agent。

## 许可

[Apache-2.0](LICENSE)。用了其他许可的部分，以及名字和标志，见 [NOTICE](NOTICE)。
