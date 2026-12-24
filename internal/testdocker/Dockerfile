# What a Space's container needs of its image, put on top of the machine for the
# SSH tests, so that nothing more has to be fetched. deploy/machine has the one
# that is used.
ARG BASE
FROM ${BASE}
RUN useradd --create-home --uid 1000 --shell /bin/bash agent \
 && echo 'agent ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/agent
USER agent
WORKDIR /home/agent
