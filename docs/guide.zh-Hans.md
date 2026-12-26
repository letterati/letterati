# 使用说明

[English](guide.md)

Letterati 运行在你自己的电脑或服务器上，只给一个人用，用你接上的模型。它还很年轻，会经常变，升级前请先备份。下面的命令都在放着 `compose.yaml` 的目录里执行。

## 升级

先[备份](#备份和恢复)：升级以后，只能靠备份退回去。然后在 `compose.yaml` 里 `x-image` 开头的那一行写上新的版本号，再执行

```sh
docker compose pull
docker compose up -d
```

数据都在。旧版本打不开新版本升级过的数据：它不会启动，会在 `docker compose logs core` 里说明原因，什么也不改。如果版本说明里提到 `compose.yaml` 或 `letterati.toml` 也变了，先换成新的。从源码运行的，`git pull` 以后重新构建。

## 备份和恢复

备份时只需要停下 `core` 这个服务，免得两份数据之间又进来消息或文件。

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

Agent 会在那里重新得到容器，里面是空的；容器里的东西和别的机器上的一样，要自己复制出来保存。Kibotos Cloud 里的机器和上面的文件都还在那边，恢复后的 Letterati 会接着用。原来的机器上容器还在，会接着用；要在那里恢复，先用 `docker compose down --volumes` 腾出地方，它会删掉那里现有的全部数据。从源码运行的，在克隆下来的仓库里执行，两个文件名前加上 `backup/`，最后一条加上 `--build`。不要让两份同时运行，否则两边都会以你的 Agent 的身份行动。

数据库和文件要用同一次备份的。只有数据库记着、存储里没有的文件，消息还在，但打不开了；只在存储里有的文件，除了占地方没有别的影响。

## 模型

写第一封信时就能连接服务商，也可以到“设置 → 管理后台 → 服务商”里连接：可以用 ChatGPT 订阅，可以填 Anthropic、OpenAI、Gemini 或 OpenRouter 的 API 密钥，也可以填地址连接任何兼容 OpenAI Chat Completions API 的服务，比如 Ollama、vLLM 或 DeepSeek。服务就在同一台电脑上时，地址里的 `localhost` 要写成 `host.docker.internal`，并且让它不只监听 127.0.0.1。它的模型必须会调用工具。这一页还会写明每个服务商怎样计费、用在哪里。填进去的内容会加密保存，加密用的钥匙在 `core-data` 卷里，和数据库分开放。钥匙丢了，别的数据都还在，只要重新连接模型。

在“模型与用途”里，每种用途有一个列表，最多六个模型，顺序由你定：按住序号拖动，或者用箭头。没有列出的模型，什么都收不到。

- **对话：**Agent 每次醒来都从第一个模型开始。它连不上、密钥失效或额度用完时，就由下一个接着对话，内容也会发给下一个的服务商。刚出过错的模型会先跳过一阵，页面上写着到什么时候。如果问题要你处理才会好，对话里会有一行小字说明改用了哪个模型，只说一次。
- **外部对话：**[和其他人私聊](#与其他人私聊)时用的模型。列表空着时，用“对话”的模型。
- **网页搜索：**Agent 不需要 Space 也能搜索，默认用第一个模型，也可以自己选用列表里别的。搜索失败时它会知道，也知道还能换哪些。ChatGPT、OpenAI、Gemini 和 OpenRouter 的模型可以搜索。列表空着时，就用 Agent 对话的第一个模型，只要它是其中之一。
- **语音转写：**见[说话](#说话)。

在管理后台 Agent 的页面上，可以给它单独设置对话、外部对话和搜索的列表。单独设置的列表会代替整个默认列表，默认列表再怎么改也不影响它。

断开服务商后，它的模型仍留在列表里原来的位置，标为“未连接”，重新连接之前会跳过它们。一个 Agent 的对话列表里没有任何已连接的模型时，它无法回应。OpenAI 兼容的服务商不同：断开后就不再保留，它的模型会从所有列表里移除；Agent 单独设置的对话模型一个都不剩时，就改用默认列表。断开之前，页面会写明涉及哪些列表。

## 说话

对 Agent 可以说话，不只是打字：在 Telegram、飞书或 Lark 里发语音消息，或者按输入框旁的麦克风，看过转出来的文字再寄出。**录音会发给“模型与用途”里“语音转写”的第一个模型，只有它失败或太慢时才发给列表里的下一个**，不发给别人。所有模型加起来最多用一分钟。一起发过去的还有在场的 Agent 的名字、它们对你的称呼，以及你或 Agent 给聊天室起的名字，好让这些字不写错。没有改过这个列表时，里面有一个模型：连着 Gemini 就用 Gemini 的，否则用 OpenAI 的。也可以选用兼容 OpenAI 音频转写 API 的服务，比如自己搭的 Whisper；或者把列表清空，那样语音消息就只是一个文件。

语音消息留在对话里，可以重听。在浏览器里录的音，Letterati 只留下文字。浏览器只在 HTTPS 页面上录音，在同一台电脑上用 `localhost` 打开也可以。

## 文件

你和 Agent 互相发的文件，存在 Compose 一起启动的对象存储里，在 `storage-data` 卷上；`postgres-data` 上的数据库只记着有哪些文件。一个文件最大 1 GB。要改大小，或者换成别的支持 S3 的存储，改 [`letterati.toml`](../letterati.toml) 里的 `[storage]`；换了别的存储，那里的文件要在那里备份。

## 机器

Agent 会随第一封信得到一台自己的机器，不想给可以关掉：它是这台电脑上的一个容器，常用的工具都装好了，Agent 在里面想做什么都行。到“设置 → 管理后台 → Space”里可以再新建，也可以通过 SSH 连接 Linux 机器，或者在 [Kibotos Cloud](#kibotos-cloud) 里新建。把哪些交给一个 Agent，在它的页面上设置，点对话上方它的名字就能打开。容器会一直用创建时的镜像，直到你在“Space”里重建它。想用新的镜像，先在 [`letterati.toml`](../letterati.toml) 的 `[machines]` 下写上新的版本号，再执行 `docker compose restart keeper`。

- 拿到 Docker 的 socket 就等于拿到这台电脑的 root。只有一个很小的服务 `keeper` 有它，Letterati 的其他部分没有。不想要容器，就从 [`compose.yaml`](../compose.yaml) 里去掉这个服务，再执行 `docker compose up -d --remove-orphans` 和 `docker compose restart core`，其他功能不受影响。
- 容器和这台电脑共用内核，隔离不如虚拟机。它连不到 Letterati 和数据库，但能上网，也可能连到你的局域网。想隔得更远，就连接一台放在别处的机器。
- `docker compose down` 不会停掉这些容器，免得里面正在做的事丢掉。在那之后，下面的命令会停止并删除它们，连同里面的一切：

```sh
name=${COMPOSE_PROJECT_NAME:-letterati}-machine
label=label=letterati.keeper=$name
docker rm -f $(docker ps -aq --filter $label)
docker volume rm $(docker volume ls -q --filter $label)
docker network rm $name
```

### Kibotos Cloud

[Kibotos Cloud](https://kibo.to) 能随时新建 Linux 机器。它是另一家服务，要先在那边有账号，费用也由它收取。

1. 在 [Kibotos 的控制台](https://dash.kibo.to)里新建一把 API 密钥。它只需要一项权限：Workspace，选“读和写”，其他的可以去掉。如果只勾选了部分可用区，用它就找不到别的可用区里的机器。密钥会过期，默认 90 天。怎样新建和轮换，见 [Kibotos 的文档](https://docs.kibo.to/zh/docs/docs/authentication/)。
2. 到“设置 → 管理后台 → Space”里填上密钥。它和模型的密钥一样加密保存，Agent 和机器都看不到。过期后，在同一个地方换上同一个组织的新密钥，原来的机器会接着用。
3. 在那里新建机器，只要起个名字。点开“更多选项”，可以选可用区和规格，以后不能再改。新的 Agent 自己的机器是这里的容器还是那边的机器，也在同一个地方选。

机器运行的时候计费。半小时没人用，它就会停止；Agent 的命令或 Coding Agent 还在上面工作时不会停。再用到时它会自动启动，要等一小会儿。打开“持续运行”，它就不再停止，也会一直计费。万一 Letterati 自己不在了，机器会在一小时内自己停下。停止的机器还收哪些费用，比如磁盘，以 Kibotos 的说明为准。

机器停止后文件都在，程序会结束，Agent 自己留在后台的也一样。删除 Space，就会删除 Kibotos Cloud 里的那台机器，文件也在内。如果那时连不上 Kibotos，或者密钥不被接受，Letterati 会继续试，“Space”页面上会显示还有几台没删掉。这些机器的名字都以 `letterati-` 开头，别的机器 Letterati 不会碰。

要在这种机器上安装或登录 Coding Agent，你自己的电脑上要有 Kibotos 的命令行工具 `kibo`。要执行的命令在新建聊天室的页面上有。

## Skill

Agent 摸索出一件事怎么做以后，可以写成 Skill 记下来：每个是它的主 Space 里 `~/skills/` 下的一个目录，用 [Agent Skills](https://agentskills.io) 的格式，里面有一份 `SKILL.md`，用到的脚本也放在一起。所有 Skill 的名字和简介一直在它眼前，正文等用到时再读。有自己独占的主 Space 的 Agent 才有 Skill；你授权它使用的机器，Letterati 不会去上面找。

Letterati 会保存每一个版本，存在数据库和对象存储里，所以[备份](#备份和恢复)里也有。主 Space 换了机器，或者容器丢了文件，Skill 会放回去，但它们用到的软件不会重装。在管理后台那个 Agent 的页面上，点“Skill”可以看到它们，还有以前的版本、删掉的，以及哪些没有收录、为什么。

想把别人写的 Skill 给 Agent，在对话里把链接或文件发给它就行。它会当成说明书来读，把用得上的整理成自己的 Skill。

## 与其他人私聊

Agent 在 Telegram、飞书或 Lark 上有了账号以后，别人也能在那里给它写信。**在你允许之前，谁都不能和它聊。** 点对话上方 Agent 的名字打开它的页面，在“联系人”里可以看到谁写来过，并对每个人单独决定：允许、屏蔽，或者跟随默认策略。默认策略改成允许以后，任何能找到这个 bot 的人都可以和它私聊，包括陌生人。

- 没有得到允许的人写来的，Letterati 只保留文字和文件名，不下载任何文件。对方不会得到回复，Agent 也不会被唤醒。它可以去查看，也可能告诉你有人想和它聊。对你屏蔽的人，即使有提醒唤醒了它，它也无法写给对方。
- 得到允许的人和 Agent 单独聊。它会为每个人各记一份笔记，在管理后台的“记忆”里可以看到。你们的对话、它的记忆和 Skill、它的 Space 和网页，在那里都用不到；需要问你或者想告诉你的，它会传话给你们对话里的自己。对方发来的内容和你发的一样保存，语音也照[上面说的](#说话)转成文字。模型支持图片时，Agent 能看到图片，别的文件在那里打不开；它只能用文字回复。
- 每个人 24 小时内最多唤醒 Agent 48 次，这个数可以改。用完以后写来的，等有了次数再一起看。
- **这些对话你全都能看到，Letterati 不会告诉对方。** 请你自己告诉他们。有人写来时，Letterati 也不会通知你，要不要让你知道由 Agent 判断。你在那里写的话只有 Agent 看得到，它也可以单独回你，对方看不到。
- 同一个人在两个平台上的账号，对 Letterati 来说是两个人。

在 Telegram 上，知道用户名的人都能找到 bot。在飞书和 Lark 上，只有应用“可用范围”之内的人才能找到它。想让更多人用，在开发者后台创建一个可用范围更大的新版本并通过审核，或者请企业管理员在管理后台修改可用范围。应用要有 `contact:contact.base:readonly` 和 `contact:user.base:readonly` 两项权限，并且对方在应用的通讯录权限范围之内，才看得到对方的名字；看不到时，用 ID 的末尾几位代替。

## Coding Agent

Codex、Claude Code、Antigravity 和 Pi 都用它们原本的程序，用的是你自己在那边的账号。先到“设置 → 管理后台 → Space”里准备一台机器，在上面安装并登录，要执行的命令在新建聊天室的页面上有。这台机器不能是某个 Agent 独占的。然后和它开一个聊天室，选好它在哪个目录里工作。想让一个 Agent 把工作交给它，就在聊天室里邀请这个 Agent：点开右上角的“聊天室信息”就能邀请。已经开着的聊天室，里面最多只有一个 Agent 的话，也可以在同一个地方邀请它进来。它来了以后会一直在，有人对它说话才开始工作。它自己的设置不允许的事，会先问你；你也可以让它不用问。

Agent 也能邀请它，可以新开一个聊天室，也可以邀请到你们正在聊的这个里。Agent 有自己独占的 Space 时，还能让它在那里工作。那里都是 Agent 自己的东西，所以它做什么都不问，除非程序本身不允许这样。只有这个 Agent 在聊天室里、并且还独占着那个 Space，它才能工作。程序 Agent 可以自己装，登录要由你来。

Pi 自己从来不问，所以由 Letterati 替它问：每次执行命令、改文件、用别的工具之前都会先问你，读文件不问。这只是问一声，不是沙箱：你点了允许，它就能做你在那台机器上的账号能做的任何事。你给 Pi 装的扩展也会照常运行，它们自己做的事，没有人会来问你。

## 暂停和道别

两者都在 Agent 页面的最后，都不会删除任何东西。

想让一个 Agent 先歇一阵，就暂停它。它手里的事马上停下，什么都不会唤醒它，也不会为它请求模型，它自己的容器和云端机器会停下。这期间找它的，都等到你让它继续。

更长的时间里用不着它，就和它道别。它会收好手上的事，在 15 分钟之内和你说声再见。之后它的提醒会取消，共用的 Space 会交还，有别人在的聊天室它会离开，只有它的聊天室会归档。对话、记忆和它独占的 Space 都留着，其中的容器和云端机器会停下。这期间你在消息平台上写给它的话不会留着。读过它最后的话，它就不在侧栏里了。到“设置 → 管理后台”里，它排在其他 Agent 之后，随时可以在那里重逢。
