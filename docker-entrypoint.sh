#!/bin/sh
# Starts as root only to fix ownership and find the Docker socket's group, then drops to "depozo".
set -e
umask 077
if [ "$(id -u)" = 0 ]; then
  if [ "$(stat -c %u /data)" != 1000 ]; then chown -R depozo /data; fi
  if [ -S /var/run/docker.sock ]; then
    gid=$(stat -c %g /var/run/docker.sock)
    group=$(getent group "$gid" | cut -d: -f1)
    if [ -z "$group" ]; then
      group=dockerhost
      addgroup -g "$gid" "$group"
    fi
    addgroup depozo "$group" 2>/dev/null || true
  fi
  exec su-exec depozo depozo "$@"
fi
exec depozo "$@"
