# A machine for the Space tests: what a fresh Debian server offers, and git. It
# runs on the test host's loopback only, so root's password is no secret.
FROM debian:13-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends git openssh-server sudo procps \
 && rm -rf /var/lib/apt/lists/* \
 && mkdir -p /run/sshd \
 && echo 'root:letterati-test' | chpasswd \
 && printf 'PermitRootLogin yes\nMaxStartups 100\nPerSourcePenalties no\n' > /etc/ssh/sshd_config.d/test.conf
CMD ["/usr/sbin/sshd", "-D", "-e"]
