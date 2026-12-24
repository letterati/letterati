# syntax=docker/dockerfile:1

# What a container that an agent works in is made from: a small Linux computer
# with the tools that most work needs, and no coding agents. Whatever else is
# needed is installed in the container and lasts until that is made anew; only
# the home directory outlasts it. The keeper (internal/keeper) counts on the user
# `agent` with this home, and on nothing else in here: the core puts its daemon
# there itself, so that an image is never too old for a core.
#
# The Node version is that of mise.toml.

FROM node:24.24.0-trixie-slim AS node

FROM debian:13-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      build-essential ca-certificates curl git jq less locales openssh-client procps \
      python3 python3-pip python3-venv ripgrep sudo unzip \
 && rm -rf /var/lib/apt/lists/* \
 && printf 'en_US.UTF-8 UTF-8\nzh_CN.UTF-8 UTF-8\n' > /etc/locale.gen && locale-gen
COPY --from=node /usr/local/ /usr/local/
# The container is the wall, not the user in it: an agent may set it up as it
# likes.
RUN useradd --create-home --uid 1000 --shell /bin/bash agent \
 && echo 'agent ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/agent
ENV LANG=en_US.UTF-8
USER agent
WORKDIR /home/agent
CMD ["sleep", "infinity"]
