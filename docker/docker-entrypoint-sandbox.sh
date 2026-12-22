#!/bin/bash
# WeKnora app sandbox bootstrap wrapper.
#
# 为什么需要它：
# 1. docker 沙箱模式下，app 要通过 /var/run/docker.sock 在宿主机上
#    `docker run weknora-sandbox` 执行技能脚本；
# 2. 镜像原始 entrypoint 最后用 gosu 把进程降权到 appuser(uid 1000)，
#    gosu 只按 /etc/group 初始化补充组，compose 的 group_add 在非 root
#    进入时会被丢掉，所以必须在降权前把 appuser 加进 socket 属组；
# 3. 加组后再把控制权交回镜像自带的 entrypoint（其中完成内置技能合并
#    和 gosu 降权），不改变原有启动行为。
set -e

SOCK=/var/run/docker.sock

if [ -S "$SOCK" ]; then
    SOCK_GID=$(stat -c %g "$SOCK")
    SOCK_GROUP=$(getent group "$SOCK_GID" | cut -d: -f1 || true)
    if [ -z "$SOCK_GROUP" ]; then
        SOCK_GROUP=dockersock
        groupadd -g "$SOCK_GID" "$SOCK_GROUP"
    fi
    if ! id -nG appuser | tr ' ' '\n' | grep -qx "$SOCK_GROUP"; then
        usermod -aG "$SOCK_GROUP" appuser
    fi
fi

exec /app/scripts/docker-entrypoint.sh "$@"
