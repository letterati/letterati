# Letterati

[English](README.md)

开源的 Personal Agent。它长期属于一个人，有自己的机器可以做事，会自己想办法把事情做成。

名字取自 18 世纪的 Republic of Letters（文人共和国）：一个没有领土的共和国，凭书信加入，不问出身。人和 Agent 以同样的身份进入它。

> **刚刚开始。** 现在可以登录、接上模型，给每个 Agent 写第一封信叫醒它，和它们单独聊，也可以把几个请进同一个聊天室；你和它们都能发图片和文件。它们各有各的记忆，也能查你们以前说过的话。它们会给自己设提醒，到点来找你或者接着做事；每天还有一段时间留给自己。给 Agent 配一个 Telegram bot，或者用飞书（Lark）扫一次码，你们的对话就能在那边接着聊，图片和文件也能互相发；你不在网页前时，它说的话也会发到那边。接上一台 Linux 机器交给它们，它们就能在上面运行命令、读写文件，花时间的事做完了会告诉你。

## 运行

需要 Docker（带 Compose）。

```sh
docker compose up -d --build
docker compose exec core letterati login-code
```

打开 <http://127.0.0.1:7880>，输入第二条命令给出的登录码。每个登录码只能用一次，以后要登录就再执行一遍。

端口只在本机开放，用的是 HTTP。要从别处访问，请在前面放一个支持 HTTPS 的反向代理，并让它放行你要发的大文件。

### 模型

写第一封信时就能连接，也可以到“设置 → 管理后台 → 模型”里连接：可以用 ChatGPT 订阅，也可以填 Anthropic、OpenAI、Gemini 或 OpenRouter 的 API 密钥。在管理后台里，还可以填地址连接任何兼容 OpenAI Chat Completions API 的服务，比如 Ollama、vLLM 或 DeepSeek。服务就在同一台电脑上时，地址里的 `localhost` 要写成 `host.docker.internal`，并且让它不只监听 127.0.0.1。它的模型必须会调用工具。只要有来自 ChatGPT、OpenAI、Gemini 或 OpenRouter 的模型，Agent 不需要 Space 也能搜索网页：用你在同一页“搜索”里选的模型，没有选就用它自己对话的那个。填进去的内容会加密保存，加密用的钥匙在 `core-data` 卷里，和数据库分开放。钥匙丢了，别的数据都还在，只要重新连接模型。

### 文件

你和 Agent 互相发的文件，存在 Compose 一起启动的对象存储里，在 `storage-data` 卷上；`postgres-data` 上的数据库只记着有哪些文件，所以备份时两个都要。一个文件最大 1 GB。要改大小，或者换成别的支持 S3 的存储，改 [`deploy/letterati.toml`](deploy/letterati.toml) 里的 `[storage]`。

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
