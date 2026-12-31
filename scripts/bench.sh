#!/bin/sh
# Measures memory and page times with 50 repositories, one of them with 10,000 commits.
# Usage: docker build -t depozo . && sh scripts/bench.sh [image]
set -e
image=${1:-depozo}
name=depozo-bench
url=http://127.0.0.1:18081 # localhost costs 200 ms on Windows
trap 'docker rm -fv $name >/dev/null 2>&1; rm -f bench.jar' EXIT
docker run -d --name $name -p 127.0.0.1:18081:8080 -e DEPOZO_URL=$url "$image" >/dev/null
until curl -sf $url/healthz >/dev/null; do sleep 0.2; done
key=$(docker logs $name 2>&1 | sed -n 's/.*key=//p')
curl -s -o /dev/null -c bench.jar $url/setup --data-urlencode "key=$key" -d name=bench -d password=bench-bench
for i in $(seq 50); do curl -s -o /dev/null -b bench.jar $url/new -d name=repo-$i; done
MSYS_NO_PATHCONV=1 docker exec -u depozo $name sh -c '
i=0
while [ $i -lt 10000 ]; do
  i=$((i + 1))
  d="line $i"
  printf "commit refs/heads/main\ncommitter B <b@b> %d +0000\ndata 2\nc\nM 100644 inline dir%d/file%d.go\ndata %d\n%s\n" $((1700000000 + i)) $((i % 40)) $((i % 900)) ${#d} "$d"
done | git --git-dir=/data/repos/1.git fast-import --quiet'
docker restart $name >/dev/null
until curl -sf $url/healthz >/dev/null; do sleep 0.2; done
echo "idle memory: $(docker stats --no-stream --format '{{.MemUsage}}' $name)"
curl -s -o /dev/null -b bench.jar $url/account # wakes the session up
for p in /repo-1 /repo-1/tree/main /repo-1/tree/main/dir1; do curl -s -o /dev/null -b bench.jar -w "%{time_starttransfer} %{http_code} first visit $p\n" $url$p; done
for p in / /repo-1 /repo-1/tree/main /repo-1/commits/main '/repo-1/commits/main?page=150' /repo-1/tree/main/dir1 /repo-1/blob/main/dir1/file1.go /repo-1/commit/main /repo-1/issues; do
  for i in 1 2 3 4 5 6 7 8 9; do curl -s -o /dev/null -b bench.jar -w '%{time_starttransfer} %{http_code}\n' "$url$p"; done |
    sort -n | sed -n "5s|\$| $p|p"
done
echo "memory after use: $(docker stats --no-stream --format '{{.MemUsage}}' $name)"
