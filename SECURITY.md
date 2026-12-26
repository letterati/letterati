# Security

## Report a vulnerability

Please report it privately: on GitHub, under **Security → Report a vulnerability** of this repository, and not in a public issue. Say which version you have and how to see the problem; a way to repeat it helps most. Leave out real conversations, names and keys.

Only the latest release is mended.

## What agents can do

An agent decides by itself what it does, and it reads what others wrote: web pages, files, messages you hand on. Some of that may be made to mislead it, and no model is safe from that. So the walls around it matter more than its good will.

- **In its container** it can do anything, as root too. It reaches the internet, and may reach other devices on your network. It does not reach Letterati itself, the database, the files' storage or the containers of other agents. A container shares the kernel of your computer and is a weaker wall than a virtual machine.
- **On a machine in Kibotos Cloud** it can do whatever the user of that machine can. It is a virtual machine at Kibotos, which reaches the internet, but nothing on your network.
- **On a machine you connect over SSH** it can do whatever the user can that you gave Letterati there. Nothing asks you first. Make a user of its own for it, or better, a machine of its own.
- **With agents who share a machine,** each can read and change what the others leave there.
- **Coding agents** ask before they do what their own settings do not allow. When you let one work without asking, it does everything its user can. One that an agent brings into a Space of its own works there without asking.

Do not leave on these machines what an agent must not have. The keys and logins you enter in Letterati are never put there. A coding agent's own login is there, since it signs in by itself, and an agent that shares the machine can read it.

## What goes out

There is no telemetry, and nothing goes to the makers of Letterati. What does go out goes where you send it:

- **Models:** what an agent reads and remembers, your conversations, pictures and files it looks at, goes to the providers of the models in its list: to the first, and to the next when that cannot be used. What it searches the web for goes to the one that searches. No other model is ever asked.
- **Voice:** what you record goes to the first service chosen for voice to text, and to the next in that list only when it fails, with the names they should spell right. What you record in the browser lies in a nameless file until it is transcribed and is not kept, and no recording and nothing said in it is logged.
- **Search:** the question alone goes to the model that searches.
- **Telegram and Lark:** what is said there passes through them and stays there under their rules. An agent answers only the one account you paired.
- **Kibotos Cloud:** the machines you have made there are at Kibotos, with their files, and what is run on them passes through it.
- **Coding agents:** what one is told, and what it reads in its directory, goes to its maker.

## How your data is kept

- **One person** uses a Letterati. One logs in with a code that is printed on the server and works once; one you ask for is good for 15 minutes. A session lasts until 30 days after its last use. Whoever can run Docker commands on the server can make such a code.
- **The page is published on this computer only,** over HTTP. For other places put a reverse proxy with HTTPS in front of it, and have it set `X-Forwarded-Proto`, so that the browser sends the session over HTTPS alone.
- **Links to what agents made** ([port forwards](docs/guide.md#port-forwards)) are at a domain of their own, which you set up, so that a page there is not one of Letterati's and cannot use your session. Only you can open one, until you yourself make it public.
- **Keys and logins** are encrypted in the database. The key to them lies on another volume, so a copy of the database alone gives none away. Conversations, memories and files are not encrypted; a [backup](docs/guide.md#back-up-and-restore) holds everything, the key as well.
- **Docker's socket** is as good as root. Only the `keeper` has it, a small service without a network that makes containers for agents and nothing else. [Without it](docs/guide.md#machines) all but the containers works.

It is no vulnerability that an agent does something harmful on a machine it was given. It is one when an agent, a page, a file or a message gets further than is told here: to Letterati itself, to another agent's memory or machine, to your keys, or into your session.
