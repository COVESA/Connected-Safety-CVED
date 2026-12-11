#!/usr/bin/env bash
# Vehicle: VISSR server (VSS 6.1 + Occupant trees) and the Occupant Manager, Memcache as state storage.
# Starts ready for occupant registration (e.g. from the mValid / License Id Reader app on port 8090).
# Crash trips are replayed on demand via /app/tripplayer (make crash) without recreating this container,
# so registered occupants and their JWTs stay intact in Memcache across replays.
set -euo pipefail

cd /app/server/vissv2server
./vissv2server -d -s memcache &
SERVER_PID=$!

for _ in $(seq 1 30); do
	[ -S /var/tmp/vissv2/memcacheDB.sock ] && break
	sleep 1
done

/app/tripplayer -init

# The Occupant Manager (HTTP, port 8090) writes occupant data received from the License Id Reader
# directly to Memcache state storage.
cd /app/client/client-1.0/occupantMgr
./occupantMgr -a ":${OCCUPANT_MGR_PORT:-8090}" -d memcache &

wait $SERVER_PID
