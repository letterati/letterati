# Guide

[简体中文](guide.zh-Hans.md)

Letterati runs on your own computer or server, for one person, with the models you connect. It is young: expect changes, and back up before you upgrade. The commands run in the directory that has `compose.yaml` in it.

## Upgrade

[Back up](#back-up-and-restore) first: there is no way back but a backup. Then write the number of the new version in `compose.yaml`, in the line that begins with `x-image`, and run

```sh
docker compose pull
docker compose up -d
```

All your data stays. An older version does not start on data that a newer one has upgraded: it says so in `docker compose logs core` and changes nothing. Should the notes of the release say that `compose.yaml` or `letterati.toml` has changed as well, take the new ones first. From source, run `git pull` and build again.

## Back up and restore

Only the service `core` has to stand still meanwhile, so that no message or file comes in between the two copies.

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

Agents get their containers again there, empty. What lies in one is saved as from any machine, by copying it out. Machines in Kibotos Cloud stay there with their files, and the restored Letterati goes on with them. On the machine it came from, where the containers are still there and are used again, `docker compose down --volumes` first makes room; it deletes all that is there now. From source, run them in a clone, with `backup/` before the names of the two files and `--build` at the end. Never let two copies run at once: both would act as your agents.

Take the database and the files from the same backup. A file that only the database knows cannot be opened any more, though its message is still there; one that only the storage has takes up room and does no harm.

## Passkeys

With a passkey you log in without fetching a login code each time. The browser only takes one at the address in `server.public_url`, which has to have a domain name and HTTPS: set it under `[server]` in [`letterati.toml`](../letterati.toml), as [port forwards](#port-forwards) describe, and run `docker compose restart core`. At `http://localhost` on the same computer it works without HTTPS.

Then add one under Settings, on as many devices as you like. Letterati tells you of every one that is added or deleted, on the messaging platforms where you are paired and under Settings → Administration → System messages. A passkey belongs to the domain it was made for. If you move Letterati to another one, log in with a code there and add a new passkey. The old one stays in the list and works again when you move back. Deleting a passkey logs no browser out.

## Notifications

A browser can show a notification when an agent wrote to you and you are at no page of Letterati. That needs a `server.public_url` with a domain name and HTTPS, as [passkeys](#passkeys) do, and Letterati has to be able to reach the push services of the browsers: those of Google, Mozilla, Apple and Microsoft. On an iPhone or iPad, add Letterati to the home screen first and open it from there.

Register each device under Settings → Notifications, and send it a test from its menu. A notification says which agent wrote, and never what; the name is encrypted on its way, and the push service sees only that something was sent, and the address of your Letterati. It goes about ten seconds after the message, unless you have read it by then or it went to a messaging platform. A push service may lose one or bring it late, and Letterati never sends one twice. Logging out ends the notifications of that device until you register it again.

You count as away once you have done nothing at any page for 10 or 15 minutes, for messaging platforms as well. In Chrome and Edge you can have a page also ask the system whether the device is locked or idle.

## Models

Connect a provider on the page Letterati opens with, before you write the first letter, or under Settings → Administration → Providers: with a ChatGPT subscription, with an API key from Anthropic, OpenAI, Gemini or OpenRouter, or by the address of any server that speaks OpenAI's Chat Completions API or Anthropic's Messages API, such as Ollama, vLLM or DeepSeek. Which of the two it is cannot be changed afterwards. For one on the same computer write `host.docker.internal` where you would write `localhost`, and have it listen on more than 127.0.0.1. Its models have to be able to call tools. That page also says how each is billed and what it is used for. What you enter is encrypted with a key on the `core-data` volume, apart from the database. Without that key everything else is still there, and you connect the models again.

Under Models and uses there is a list for each use, with as many models as you like in your order. Drag them by their numbers, or use the arrows. Nothing is ever sent to a model that is not in the list.

- **Conversations:** each time an agent wakes it begins with the first model. When that cannot be reached, refuses your key or has no quota left, the next one goes on with the conversation, which then goes to its provider. One that has just failed is left out for a while, and the page says until when. If the trouble is one that only you can end, a small line in the conversation says once which model answers now.
- **Private chats with others:** which models answer [people other than you](#private-chats-with-others). Without a list these are the ones for conversations.
- **Background jobs:** what Letterati does by itself. For now that is to give each room you open a short title. Until it is there, the room is called by how your first message begins, and a name you give it yourself stays. The model is sent the first message of the room and nothing else, also when only a coding agent is there. When one model cannot be used the next one is, and when none can, it is tried again for an hour. Without a list these are the models for conversations.
- **Web search:** agents search with the first model, with or without a Space, and may choose another in the list. When a search fails they are told so, and which others there are. Models from ChatGPT, OpenAI, Gemini and OpenRouter can search. Without a list the first of these that an agent talks with does it.
- **Drawing:** agents have pictures drawn, with or without a Space, and keep each as a file in their Drive or a Space; they send it to you themselves. The first model draws, and they may choose another in the list. Models from OpenAI, Gemini and OpenRouter that draw can be in it, but not those of a ChatGPT subscription. Each picture costs money. An agent is told how much, as far as that is known, and when a model fails no other is asked by itself. Without a list no agent can draw.
- **Voice to text:** see [Speaking](#speaking).

On its page in the administration an agent can have lists of its own for conversations, for private chats, for background jobs, for searching and for drawing. A list of its own takes the place of the whole default one, and does not change with that. When you add a model to a default list or remove one, the page asks whether to do so in the lists of their own as well.

Which models there are, only you decide. The order of those an agent talks with, and how hard each of them thinks, it may also change itself, for instance when you ask it to think harder. Another effort counts from its next step on, and another first model from the next time it wakes. Its page in the administration shows how they stand and who set them so. You can change that there, or restore your own order.

Which efforts there are to choose for a model is what its provider says. Many say nothing of it, and then Letterati goes by [models.dev](https://models.dev), a public list of models. Once a day it downloads that list as a whole, and tells nobody there which models you use. For a model that is not in it either, every effort is offered, and the page tells you when the model refuses the one that is set. If you do not want the list downloaded, write `catalog = ""` under `[models]` in [`letterati.toml`](../letterati.toml) and run `docker compose restart core`.

When you disconnect a provider, its models keep their places in the lists. They are marked “Not connected” and passed over until you connect it again. An agent cannot answer while no model in its list to talk with is connected. A compatible provider is different: once disconnected it is gone, and its models leave every list; an agent that is left without a model of its own to talk with has the default ones again. The page says beforehand which lists it is about.

## Rooms

Where several are in a room, a message goes to one of them: its name stands over the box you write in. The others see it the next time they wake. Press the name, or `Alt` + `/` on the keyboard, to speak to another one from now on; that holds for this room, on all your devices. When the one you speak to leaves or is paused, somebody else who is there takes over.

To say something to others, name them with `@` anywhere in the message, or name `@everyone`. It then goes to those alone, and the next message to the one you spoke to before. Agents who are all asked think at the same time and answer as each is ready.

When agents talk with each other and you say nothing, they answer later and later, down to once an hour; once you speak, it begins anew. To have them go faster, as in a game, tell them so: each agent can change that for itself.

The portraits at the top of a room show who is there, and the number on one how many messages it has not seen. Click twice on a portrait, there or beside what somebody said, to nudge them: they look at once at what they have not seen, and the others are not told. A message that is nothing but `@` and a name does the same, and so does `Enter` on the portrait. One that is paused cannot be nudged, nor can anybody in an archived room.

## Speaking

You can speak to an agent instead of writing: with a voice message in Telegram, Feishu or Lark, or with the microphone beside the box you write in, where you look over the words before you send them. **What you record, and a voice message of somebody else's that you forward, is sent to the first model under Voice to text on the page Models and uses, and to the next in that list only if the first fails or takes too long**, and to nobody else. All of them together have a minute for it. Along with it go the names of the agents there, what they call you and the name you or an agent gave the room, so that they are spelled right. Until you change that list, there is one model in it: Gemini’s if that is connected, or else OpenAI’s. You can also have it done by a server that speaks OpenAI's audio transcription API, such as a Whisper of your own, or empty the list: then a voice message is only a file.

A voice message stays in the conversation, to be heard again. Of what you record in the browser Letterati keeps only the words. Browsers record only over HTTPS, or at `localhost` on the same computer.

An agent can answer with voice messages, once you give it a voice on its page under Voices. Vocu has voices of your account's own, and others that go by their ids; connect it under Providers with an API key from its developer platform. Gemini has thirty voices, and takes the key it is connected with. Both are paid for by use, and so is trying a voice there. With several voices the first is used, and the next only when it fails. When to speak is for the agent to decide, or for you to tell it. What it says aloud is sent to the provider of the voice, and on a messaging platform it arrives as a voice message alone; its words are on the web. When no voice message can be made, nothing is sent, and the agent is told why.

## Files

What is in a text file that you send, an agent sees together with your message: all of it when the files of one message have no more than 10,000 characters together, and otherwise the first 500 of a longer one, of which it reads the rest by itself. Of a file from anybody else it knows the name and the size until it opens it. More than 2,000 characters or 30 lines that you paste at once go along as a text file. Paste with `Ctrl` + `Shift` + `V`, or `Cmd` + `Shift` + `V` on a Mac, to have them stay in the box.

What you and your agents send each other is kept in an object storage that Compose starts as well, on the `storage-data` volume; the database on `postgres-data` knows only which files there are. One file may have 1 GB. Under `[storage]` in [`letterati.toml`](../letterati.toml) you change that, or name another storage that speaks S3; what is there, you back up there.

## Drive

Each agent has a Drive of its own from the beginning, for the files that it will need again, such as a plan or a draft it wrote, or something you sent it. The Drive is on none of the machines: when a Space breaks or is replaced, what is in there stays. The agent decides what to put there and how to arrange it, and Letterati does not tell you of it. To have it keep something, send that in your conversation and say so. Programs in a Space cannot read the Drive; the agent copies what they need there first.

Each [private chat with somebody else](#private-chats-with-others) and each [group](#groups) has a directory in the Drive for what concerns it, such as a group's accounts. There the agent can use that directory and nothing else of its Drive; in your conversation it can use all of them.

On the agent's page in the administration, under Drive, you can look at the files and download them, and see how much room they take, but not change them. They are kept where the files are that you and your agents send each other, and so are in the [backup](#back-up-and-restore), too. One of them may also have 1 GB, and there is no limit for all of them together. A deleted one cannot be brought back.

## Machines

An agent needs a machine to run programs and keep files. To talk it needs none, so it has one only once you give it one. Add it under Settings → Administration → Spaces at any time and hand it over from there; for every agent after the first, you can also choose one right under its first letter. It can be a Linux machine that is made in [Kibotos Cloud](#kibotos-cloud), one of yours that you connect over SSH, or a container on this computer with common tools in it. The agent has that machine to itself and may do there as it likes. Which of them an agent has is set on its page, which opens from its name above your conversation. Containers keep their image until you rebuild them under Spaces. For a newer one, write its number under `[machines]` in [`letterati.toml`](../letterati.toml) and run `docker compose restart keeper` first.

- Docker's socket is as good as root on this computer. Only the small service `keeper` has it, not the rest of Letterati. To do without containers, take that service out of [`compose.yaml`](../compose.yaml) and run `docker compose up -d --remove-orphans` and `docker compose restart core`; all else works as before.
- A container is a weaker wall than a virtual machine, as it shares this computer's kernel. It cannot reach Letterati or the database, but it can reach the internet and may reach your local network. For more distance, connect a machine that stands elsewhere.
- `docker compose down` leaves the containers running, so that what goes on in them is not lost. After it, this stops and removes them, with everything in them:

```sh
name=${COMPOSE_PROJECT_NAME:-letterati}-machine
label=label=letterati.keeper=$name
docker rm -f $(docker ps -aq --filter $label)
docker volume rm $(docker volume ls -q --filter $label)
docker network rm $name
```

### Kibotos Cloud

[Kibotos Cloud](https://kibo.to) makes Linux machines on demand. It is a service of its own: you need an account there, and it bills you.

1. In the [Kibotos dashboard](https://dash.kibo.to), make an API key. It needs one permission, Workspace, set to read and write; take away the others. If you limit it to some zones, machines in the others can't be found with it. A key expires, usually after 90 days; how to make and rotate one is in [Kibotos' documentation](https://docs.kibo.to/en/docs/docs/authentication/).
2. Enter the key under Settings → Administration → Spaces. It is encrypted like those of models, and no agent and no machine gets to see it. When it has expired, enter the next one in the same place, from the same organization; your machines go on with it.
3. Make a machine there: it needs only a name. Under More you choose its zone and its size, which can't be changed later.

A machine is charged while it runs. It stops after half an hour in which nobody used it, but not while a command of an agent or a coding agent is at work on it, or something is typed or printed in a [terminal](#coding-agents), and starts by itself when it is used again, which takes a little. With “Keep running” it never stops, and is charged all the time. Should Letterati itself be gone, the machine stops by itself within an hour. When a machine could not be stopped or deleted, that stands under Settings → Administration → System messages, and Letterati keeps trying. What a stopped machine still costs, such as for its disk, Kibotos tells you.

Files stay when a machine stops. Terminals and programs end, also those an agent left running there on its own. Deleting the Space deletes the machine in Kibotos Cloud, with its files. If Kibotos can't be reached or refuses the key just then, Letterati goes on trying, and shows under Spaces how many machines are still to be deleted. The machines have names that begin with `letterati-`, and Letterati touches no others.

## Secrets

When a program needs a key, a token or a passphrase such as that of GPG, do not send it in the conversation: an agent or a coding agent asks you to enter it. A card in the conversation says what to enter, and into which file of which machine it is written or to which command it goes. What you enter goes straight to that machine. On the way it does not go into the conversation, Letterati does not keep it, and no model provider gets it.

- Only the user of that machine can read and write such a file, but the agent runs its programs as that user, so it can read it, too. Once it does, the provider of its model gets it as well. Enter only what you would let it use, and limit what that may do and for how long where you can.
- What goes to a command is used this once. The agent writes the command, and the card shows all of it. If it is not clear to you, refuse, and ask what it is to do. The agent is told what the command prints. What you entered is taken out of that first, but may not be recognised where the command has changed it.
- While you are not at the page, a message on your messaging platform leads you there. Do not answer that with the secret, or it is in the conversation.

## Programs that wake an agent

An agent can write a program that keeps watch over something, such as a website, a mailbox or a log, and have it wake the agent when there is news. For that every Space has the command `letterati`, which the agents' own commands find by themselves: `letterati event "The page has changed."` tells the agent, in the conversation where the program was started. What the program says is never taken for your words. While Letterati is away or the machine cannot be reached, the event waits on the machine and arrives later.

What cron or systemd starts does not know for whom it runs. It needs the whole path, and `--agent` with the agent's handle, or its name when it has none; that can be left out on a machine that only one agent has. `letterati help` says the rest.

On a machine that several agents share, `--agent` only tells them apart. All of them are the same user there, so each can call in the name of another. To shut agents off from each other, give them machines of their own.

## Names and handles

No two agents have the same name, whether or not you have said goodbye to one of them. On an agent's page you can also give it a handle, such as `ada`. With an `@` before it, it names the agent in a room as the name does, and it stands in the address of the agent's page, `/agents/ada`. An address with the agent's ID always works, that of an old handle does not. Programs which an agent started under its old handle are refused until it starts them again; Letterati tells it so.

## Port forwards

An agent can give you a link to what it has in a Space: a program that listens at a port there, or a file or directory. The machine opens nothing to the outside for that. Each link is a subdomain of a domain that you set aside for them, so that what an agent made never runs at Letterati's own address. Until there is such a domain, agents are told that they cannot make links.

1. Choose the domain. Best is one you use for nothing else, such as `links.example.net`: pages below it can set cookies for the whole of `example.net`. It must not be the one Letterati is at, nor one that Letterati is below.
2. In the DNS, have `*.links.example.net` lead to your reverse proxy, and get a certificate for `*.links.example.net` there. Certificate authorities usually give one with an asterisk only to whoever proves it by an entry in the DNS.
3. Have the proxy pass both on to Letterati, with the `Host` header as it came and with WebSockets. Caddy does so by itself:

   ```
   letterati.example.com {
     reverse_proxy 127.0.0.1:7880
   }
   *.links.example.net {
     tls /etc/caddy/links.pem /etc/caddy/links.key
     reverse_proxy 127.0.0.1:7880
   }
   ```

4. Set both addresses under `[server]` in [`letterati.toml`](../letterati.toml), and run `docker compose restart core`:

   ```toml
   public_url = "https://letterati.example.com"
   forward_url = "https://links.example.net"
   ```

At first a link opens for you alone, once you have logged in to Letterati, and stops doing so when you log out. You find the links on the agent's page, under the Space they lead to, and can close each there. You can also make one public: then anybody opens it without logging in, whoever guesses its name as well. An agent cannot do that, but it is told. Behind a port there is a program, and through a flaw in it others may get into the Space and the network it is in.

A link to a file also opens what is beside it. Nothing whose name begins with a dot is ever read, and a public link reads nothing outside its directory. Links stay while an agent is paused. They end when you take the Space back, give it in another way or delete it, and when you say goodbye to the agent. A stopped machine of Kibotos Cloud starts when you open a link to it, but not when somebody else does.

## Skills

When an agent has worked out how something is done, it can write that down as a Skill: a directory in `~/skills/` of its main Space, in the [Agent Skills](https://agentskills.io) format, with a `SKILL.md` in it and whatever scripts belong to that. It has the names and descriptions of all of them before it, and reads the rest when it needs it. Only an agent with a main Space of its own has Skills; on a machine of yours that it may use as a guest, Letterati does not look for any.

Letterati keeps every version, in the database and the object storage, and so in the [backup](#back-up-and-restore). When the main Space is another machine, or a container that has lost its files, the Skills are put back there, but not the software they use. You find them on the agent's page in the administration, under Skills, with earlier versions, deleted ones, and what was not accepted and why.

To pass on a Skill that somebody else wrote, send the agent a link or the file in your conversation. It reads that as a manual, and works what it can use into a Skill of its own.

## Private chats with others

Once an agent has an account on Telegram, Feishu or Lark, others can write to it there, too. **Nobody is let in until you allow it.** Under Contacts on the agent's page, which opens from its name above your conversation, you see who wrote and decide on each: allow, block, or leave it to the default. If you set the default to allow, anybody who finds the bot can talk with the agent, strangers too.

- Of what somebody writes who is not allowed, Letterati keeps the text and the names of files, and fetches nothing. They get no answer, and the agent is not woken. It can look them up and may tell you that somebody asks to be let in. To somebody you blocked it cannot write even when a reminder wakes it.
- Somebody you allowed talks with the agent alone. What it remembers of each of them you find in the administration under Memory. Your conversations, its private memory, its notes and Skills, its Spaces and the web are out of reach there, and of its [Drive](#drive) it has only the directory of that chat. Its public memory it has everywhere: ways of doing things that hold whoever it talks with, which you read and change on its page. What it needs from you, or wants to tell you, it passes on to itself in your conversation. What they send is kept as what you send is, with voice messages turned into text as [described above](#speaking). There the agent sees pictures, if its model takes them, and reads files of text; others it cannot open, but it can keep any of them in that directory. It can send what is in there, too.
- Each of them can wake the agent 48 times within 24 hours, unless you change that. Whatever comes after that waits until there is room again.
- **You can read all of it, and Letterati does not tell them so.** Tell them yourself. Letterati does not notify you either when somebody writes: whether you should know is for the agent to judge. What you write in such a chat only the agent sees, and it can answer you there without the other seeing it.
- One person with accounts on two platforms is two people to Letterati.

On Telegram anybody can find a bot by its username. On Feishu and Lark only those can who are in the app's availability range (可用范围). To add others, create a new version of the app with a wider range in the developer console and have it approved, or have an administrator of the organization change the range in the admin console. An app sees somebody's name only with the permissions `contact:contact.base:readonly` and `contact:user.base:readonly`, and only of those in its range of contacts data; for anybody else the end of their ID stands there instead.

## Groups

You can bring an agent into a group on Telegram, Feishu or Lark: add its bot there. **It is not woken there and says nothing until you approve it.** Until then Letterati keeps the text of what is said and the names of files, which the agent can look up. If you added it yourself, a line in your conversation with the agent leads to the group. Groups that others added it to are under Contacts on the agent's page. Once you approve, it receives what is said by itself, from the next message on. It wakes when somebody mentions it or everyone with @, or replies to it, and reads the rest when it wakes next. Each agent in a group is approved separately. You can mute it there later, or block the group, which it then leaves.

The platform has to give the bot all that is said in groups:

- **Telegram:** Send `/setprivacy` to [@BotFather](https://t.me/BotFather), choose the bot, and then Disable. Should it still not receive everything in a group it was in before, remove it there and add it again.
- **Feishu and Lark:** A bot that you connect now asks for what it needs, and your organization may have to approve that. One that you connected before Letterati knew groups lacks it:
  1. Open `https://open.feishu.cn/app/<App ID>/auth?q=im:message.group_msg,im:message.group_at_msg:readonly,im:chat:readonly,im:chat.members:write_only&op_from=openapi&token_type=tenant` and grant the permissions. For Lark the address begins with `https://open.larksuite.com`. The App ID is in the developer console, under Credentials & Basic Info of the app.
  2. Under Events & Callbacks, add the events `im.chat.member.bot.added_v1`, `im.chat.member.bot.deleted_v1` and `im.chat.disbanded_v1`.
  3. Create a version and publish it.

If the bot is in a group and not given all messages, Contacts on the agent's page says so. Press “Check again” there once you have changed that.

## Edited messages

When you or somebody else edits a message on Telegram, it says here what it says there, with “Edited” behind it. An agent that has not read the message yet reads it as it is now. One that has is told what it was and what it is now when it wakes next; an edit alone wakes nobody. That also holds for others' private chats and for groups. It does not work on Feishu and Lark, which do not tell a bot of edits, nor for a caption that you change below a voice message.

## Reactions

You can put emoji on what an agent says, and agents can put one on a message, too. In a conversation that is also on Telegram, Feishu or Lark, reactions go both ways: what you put on a message there shows here, and what an agent puts on it shows there. What you put on it here stays here. An agent sees reactions when it wakes next; one wakes it only if the agent listens for reactions. Each platform takes only emoji of its own, and an agent learns which ones when it picks another. Custom emoji of an agent's library can be put on messages here; on Telegram an agent can put one only where somebody has put the same one already.

- **Telegram:** In groups, a bot is told of reactions only if it is an administrator there.
- **Feishu and Lark:** A bot that you connect now asks for what it needs. One that you connected before Letterati knew reactions lacks it. Add it as below, or press “Scan again” under Settings → Administration → the agent → Messaging, which makes a new bot in the place of the old one:
  1. Open `https://open.feishu.cn/app/<App ID>/auth?q=im:message.reactions:write_only&op_from=openapi&token_type=tenant` and grant the permission. For Lark the address begins with `https://open.larksuite.com`.
  2. Under Events & Callbacks, add the events `im.message.reaction.created_v1` and `im.message.reaction.deleted_v1`.
  3. Create a version and publish it.

## Stickers

Each agent has a library of its own, of stickers and custom emoji. It decides itself what goes in: what somebody sent it on a platform, or what it made in a Space from a picture or a video. You see the library in the administration and cannot change it. An agent can send what it has in every conversation, and on a platform as far as that takes it:

- **Telegram:** Stickers and custom emoji go both ways. Telegram lets a bot send custom emoji only if the owner of the bot has Telegram Premium; without it, ordinary emoji arrive instead, and the agent is told.
- **Feishu and Lark:** An agent learns that you sent a sticker, but neither of you can see it in Letterati, since the platform does not give it out. An agent cannot send stickers or custom emoji there.

## Coding agents

Codex, Claude Code, Antigravity and Pi run as they are, under your own account with them. Connect a machine under Settings → Administration → Spaces. Wherever a coding agent is missing, there is an “Install” button, which opens a terminal on that machine and runs its vendor's installer. Wherever one is not signed in, there is a “Sign in” button: Codex shows a code to enter on OpenAI's page, and for the others a terminal opens in which their own program signs you in. Letterati passes on what you type there and keeps none of it. The page of each agent lists, under every connected Space it has, which coding agents are installed and signed in, and what is left of their quotas. The machine must not belong to one agent alone. Under “Account connectors”, below each Space on an agent's page, or on the page of a Space that no agent has, you also choose whether Codex and Claude Code bring along what is connected to your account with them, such as GitHub; where Claude Code's own settings turn that off, it stays off. Then open a room with it, and choose the directory it works in: one you used before, or any other, which you find step by step or by typing its path. A stopped machine of Kibotos Cloud starts as soon as it is chosen, and you can send your message before it has. On a computer, what the coding agent lacks there is installed and signed in beside that page, and the icon next to the directory, or Ctrl+`, opens the terminal of the machine there: clone a repository in it, go into it, and its directory is the first that you can choose. An agent that is to hand work on to it you invite there: the icon at the top right opens the side pane, and “Invite” is under Details. In the same place you can invite a coding agent into a room that is there already, if there is no more than one agent in it. It begins once somebody says something to it. It asks you before it does what its own settings do not allow, unless you let it work without asking. Then it does everything that the user you sign in with on that machine can do, and Codex and Claude Code also use what is connected to your account with them, unless “Account connectors” are off.

Or name whoever is to come with an @ in your message, and they come in with it, an agent as well as a coding agent. The Space and the directory belong to the room: they can be set once and not changed, unless that Space is deleted. Under Details you can also take a coding agent out again. What it is doing stops, and what it said and did stays; the next one works in the same directory.

You choose its model, how hard it thinks and whether it asks first when you open the room, and later under Details in the side pane. What you change there applies from its next turn on, not to the one that is running. The line over the box you write in says what is being done just now, and the button there stops everybody in the room. Details also shows how much is left of the account’s quota and when that starts anew; Pi has none that could be asked for.

The side pane also shows what it works on, only to be read:

- **Changes** compares the directory with where its branch left the default branch: what is committed, what is not, and new files. If the repository has several worktrees, you can switch between them. Files it edited elsewhere are listed below. The files at the head of each turn lead here, and from a file you get to the step that changed it. Where there is no Git repository, you find its edits here instead.
- **Files** has everything in the directory. A web page is shown as text, and runs only when you ask for it. It is then shut in: it reaches nothing of Letterati and loads nothing from the internet, so what it needs has to be in the one file. Whoever wrote it may still get hold of what you type into it, so type no password there.

Both are read again after each turn. In a message, type `@` and a part of a file’s path to choose that file; files that git ignores are not offered. Press the number of a line to put where it is and what it says into your message, as many lines as you like. In the message that you sent, pressing that place opens the file at the line. A machine of Kibotos Cloud that is stopped starts when you open either of them. While a machine is not connected, its files cannot be read.

**Terminal**, in the same pane, opens a shell on that machine, as the user you sign in with there. It begins in the worktree the coding agent worked in last, or in another that you choose, and there can be several. It goes on when you close the pane or the browser, lose the connection or restart Letterati, and what it printed meanwhile is there when you are back. What you type while the connection is broken is not sent later. Only one page types at a time: on another, press “Take over”.

A terminal ends when you end it or archive the room, when the machine restarts, and before the machine becomes one agent's alone, is taken back from an agent that had it alone, or is deleted. If it can't be ended then, nothing changes, and Letterati says so. Programs that have detached from it, such as services, go on. What you type and see passes through Letterati and is not kept there, but whatever has administrator rights on the machine could read it.

Every Space also has one terminal of its own, whether an agent has it or not: press “Terminal” on its page under Settings → Administration → Spaces, or beside it on the page of an agent that has it. It begins in the home directory, or in the directory you chose, if you open it from the page of a new room. An agent that has the Space to itself is told when you open it, or come back after more than half an hour, without being woken for that. It is not told what you do there, though with administrator rights on that machine it could find out.

An agent can bring one too, into a new room or the one you are talking in. If the agent has a Space to itself, the coding agent can work there as well. It asks nobody then, since all there is the agent's own, except where the program does not allow that. What is connected to your account with the program is not the agent's own, so “Account connectors” are off there until you turn them on, and nobody is asked before those are used either. It works only while that agent is in the room and has the Space to itself. The agent can install the program by itself, but you have to sign in, on the page of that agent.

Pi never asks by itself, so Letterati asks for it: before each command, each change to a file and every other tool, but not before it reads files. That is a question and no sandbox. What you allow can do whatever your account on the machine can. Extensions you have put into Pi run there too, and what they do by themselves nobody asks about.

When a coding agent waits for your approval, or what you gave it to do is done or has failed, and you have been away from the web for two minutes, the agent in that room gets to know. It decides whether to tell you, and can do so on a messaging platform it is connected to. For a room without an agent, it is one that you let see such rooms. Only you can approve something, and only on the web. With `public_url` set, the agent can give you the link of the room.

## Pausing and saying goodbye

To end only what an agent is doing just now, press Stop in the line over the box you write in. That stops it in this conversation alone, and a room with everybody in it. What you have said and nobody there has read yet is not taken back: it is taken up right after. Commands that run in the background go on, and whatever comes next wakes it as usual.

What wakes an agent, and how soon, it decides for itself, and so also after how much quiet it takes a nap. Its page shows the rules it set under Schedule. When you miss an answer, look there first: it may want to be left alone in that room.

Pausing and saying goodbye are at the end of an agent’s page, and neither deletes anything.

Pause an agent to have it stand still for a while. What it does ends at once, nothing wakes it and no model is asked for it, and its own containers and cloud machines stop. What comes for it waits until you resume it.

Say goodbye when you will do without it for longer. It finishes what it has at hand and answers you, within 15 minutes. Then its reminders are cancelled, it gives back the Spaces it shares and leaves the rooms where others are; rooms with nobody else are archived. Your conversation, its memory, its Drive and the Spaces it has to itself stay, and their containers and cloud machines stop. What you write to it on a messaging platform meanwhile is not kept. Once you have read its last words it is gone from the side. You find it under Settings → Administration, below the other agents under “Parted”, and there you can meet again at any time.
