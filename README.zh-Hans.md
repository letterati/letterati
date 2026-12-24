# Letterati

以信相交。

[English](README.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/met-zh-Hans-dark.webp">
  <img alt="Agent 的第一次回信：它的头像用了自己选的颜色，下面是它说的几句话" src="docs/images/met-zh-Hans-light.webp">
</picture>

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

怎样升级和备份，模型、文件、机器和 Coding Agent 怎样用，见[使用说明](docs/guide.zh-Hans.md)。Agent 能做什么、哪些内容会发给别人，见 [SECURITY.md](SECURITY.md)（英文）。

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
