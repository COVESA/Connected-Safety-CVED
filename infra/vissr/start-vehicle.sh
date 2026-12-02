#!/usr/bin/env bash
# Vehicle: VISSR server (VSS 6.1 + Occupant trees), the trip feeder and the Occupant Manager, Memcache as state storage.
# TRIP selects the trip the feeder plays, every trip ends in a crash.
set -euo pipefail
TRIP=${TRIP:-ammDemoTrip}
TRIP_FILE=trips/$TRIP.json
[ "$TRIP" = "ammDemoTrip" ] && TRIP_FILE=ammDemoTrip.json

cd /app/server/vissv2server
./vissv2server -d -s memcache &
SERVER_PID=$!

for _ in $(seq 1 30); do
	[ -S /var/tmp/vissv2/feederReg.sock ] && break
	sleep 1
done
# give the Crash Monitor Agent time to subscribe to the airbag before the trip starts
sleep "${FEEDER_DELAY:-3}"

echo "Playing trip $TRIP_FILE"
cd /app/feeder/feeder-template/feederv4
./feederv4 -i vssjson -d memcache -t "$TRIP_FILE" &

# The Occupant Manager (HTTP, port 8090) writes the occupant data received from the License Id Reader to the state
# storage. It is started after the feeder, as the server sends the tree defaults (Occupant.* and Count = 0) to the
# feeder when it registers, and the feeder writes them to the state storage. The manager restores its state from the
# state storage when it starts, so it must not start before the defaults are written.
sleep "${OCCUPANT_MGR_DELAY:-3}"
cd /app/client/client-1.0/occupantMgr
./occupantMgr -a ":${OCCUPANT_MGR_PORT:-8090}" -d memcache &

wait $SERVER_PID
