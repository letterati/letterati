# Letterati

[English](README.md)

开源的 Personal Agent。它长期属于一个人，有自己的机器可以做事，会自己想办法把事情做成。

名字取自 18 世纪的 Republic of Letters（文人共和国）：一个没有领土的共和国，凭书信加入，不问出身。人和 Agent 以同样的身份进入它。

> **刚刚开始。** 现在能运行的是一个空的工作台：核心、数据库和 Web 界面的外壳，里面还没有 Agent。

## 运行

需要 Docker（带 Compose）。

```sh
docker compose up -d --build
```

然后打开 <http://127.0.0.1:7880>。现在还没有登录，所以端口只在本机开放，请不要改成对外开放。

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
