# Security

## Report a vulnerability

Please report it privately: on GitHub, under **Security → Report a vulnerability** of this repository, and not in a public issue. Say which version you have and how to see the problem; a way to repeat it helps most. Leave out real conversations, names and keys.

Only the latest release is mended.

## What agents can do

An agent decides by itself what it does, and it reads what others wrote: web pages, files, messages that you hand on or that others send it. Some of that may be made to mislead it, and no model is safe from that. So the walls around it matter more than its good will.

- **In its container** it can do anything, as root too. It reaches the internet, and may reach other devices on your network, and what listens on your own computer on more than 127.0.0.1. It does not reach the database, the files' storage or the containers of other agents, and Letterati itself only at an address where you publish it, like anybody else. A container shares the kernel of your computer and is a weaker wall than a virtual machine.
- **On a machine in Kibotos Cloud** it can do whatever the user of that machine can. It is a virtual machine at Kibotos, which reaches the internet, but nothing on your network.
- **On a machine you connect over SSH** it can do whatever the user can that you gave Letterati there. Nothing asks you first. Make a user of its own for it, or better, a machine of its own.
- **With agents who share a machine,** each can read and change what the others leave there, and its programs can call Letterati in their names.
- **Coding agents** ask before they do what their own settings do not allow. When you let one work without asking, it does everything its user can, and uses what is connected to your account with Codex or Claude Code, unless “Account connectors” are off for that machine. One that an agent brings into a Space of its own works there without asking.
- **With other people,** in private chats and groups on Telegram, Feishu or Lark, it talks only where you let it: with each [person you allow](docs/guide.md#private-chats-with-others), or with anybody who finds it if you make that the default, and in each [group you approve](docs/guide.md#groups), with all who are in it. There it has your name and bio, its public memory, what it remembers of them and one directory of its Drive, but not your conversations, its private memory, its machines or the web.

Do not leave on these machines, or type in a terminal there, what an agent must not have. The keys and logins that Letterati itself uses, such as those for model providers, messaging platforms and Kibotos Cloud, are never put there. A coding agent's own login is, since it signs in by itself, and an agent that shares the machine can read it.

What an agent or a coding agent asks you for on a [card in a conversation](docs/guide.md#secrets) goes to such a machine as well: into a file, which they can read like any other, or to a command that they wrote. On the way Letterati does not keep it and sends it to no model. But once one of them reads that file, or the command prints it in a form that Letterati does not recognise, the provider of its model gets it, too.

## What goes out

There is no telemetry, and Letterati sends nothing to its makers by itself. From a machine that reaches the internet, agents and coding agents can send what they know anywhere. Apart from that, this is what goes out, and to whom:

- **Models:** what an agent reads and remembers, its conversations with you and with others, pictures and files it looks at, goes to the providers of the models in its [list](docs/guide.md#models): to the first, and to the next when that cannot be used. Only models in your lists are ever asked, and the voices you give an agent.
- **Titles:** the first message of each room you open, also of one with only a coding agent, goes to a model for background jobs, or to one for conversations if you chose none for those. It gives the room a title.
- **Voice:** what you record, and a voice message to an agent from somebody you let in, goes to the first service chosen for voice to text, and to the next in that list only when it fails, with the names they should spell right. What you record in the browser lies in a nameless file until it is transcribed and is not kept, and no recording and nothing said in it is logged. What an agent says aloud goes to the provider of its voice, and to that of the next one only when it fails.
- **Search:** the question alone goes to the model that searches.
- **Drawing:** what an agent wants drawn goes to the model that draws, with the pictures it is to go by.
- **Telegram, Feishu and Lark:** what is said there passes through them and stays there under their rules. Once you are paired, what an agent tells you of its own accord while you are at no page of Letterati goes there as well.
- **Notifications:** when you [register a browser](docs/guide.md#notifications) for them, the push service of its maker learns when one is sent, and the address of your Letterati. Which agent wrote goes along encrypted, and what it wrote not at all.
- **Kibotos Cloud:** the machines you have made there are at Kibotos, with their files, and what is run on them passes through it.
- **Coding agents:** what is said in the room of one, and what it reads on its machine, goes to its maker, or to the provider that you set up in it, as with Pi.
- **The list of models:** once a day Letterati downloads a public list from models.dev as a whole, so that nobody there learns which models you use. You can [turn that off](docs/guide.md#models).

## How your data is kept

- **One person** logs in to a Letterati, with a code that is printed on the server and works once; one you ask for is good for 15 minutes. Whoever can run Docker commands on the server can make such a code. A [passkey](docs/guide.md#passkeys) that you add logs you in as well. Adding or deleting one takes a code or a passkey used within the last ten minutes, and Letterati tells you of it. A session lasts until 30 days after its last use.
- **The page is published on this computer only,** over HTTP. For other places put a reverse proxy with HTTPS in front of it, and have it set `X-Forwarded-Proto`, so that the browser sends the session over HTTPS alone.
- **Links to what agents made** ([port forwards](docs/guide.md#port-forwards)) are at a domain of their own, which you set up, so that a page there is not one of Letterati's and cannot use your session. Only you can open one, until you yourself make it public.
- **Keys and logins** are encrypted in the database. The key to them lies on another volume, so a copy of the database alone gives none away. Conversations, memories and files are not encrypted, nor is a key that somebody wrote in one of them. A [backup](docs/guide.md#back-up-and-restore) holds all of this, the key as well, but not what is on the machines.
- **Docker's socket** is as good as root. Only the `keeper` has it, a small service without a network that makes containers for agents and nothing else. [Without it](docs/guide.md#machines) all but the containers works.

It is no vulnerability that an agent does something harmful on a machine it was given, or reads what you entered for a file there. It is one when an agent, a page, a file, a message or somebody who writes to an agent gets further than is told here: to Letterati itself, to another agent's memory or machine, to the keys and logins that Letterati keeps, from others' chats to your conversations, or into your session.
