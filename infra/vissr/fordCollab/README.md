# Ford collaboration files

Demo files from the Ford / COVESA collaboration that are not in VISSR yet. The Dockerfile copies them over the VISSR
checkout; delete each one when it is part of VISSR.

| File | Copied to |
|---|---|
| `cma/` Crash Monitor Agent | `client/client-1.0/cma/` |
| `occupantMgr/` Occupant Manager, HTTP server for the License Id Reader app, see `occupantMgr/API.md` | `client/client-1.0/occupantMgr/` |
| `forest/*.binary`: VSS 6.1.2, Occupant 0.2.0 and the VSS type tree | `server/vissv2server/forest/` |
| `forest/*.yaml` sources of the trees | not copied, for reference |
| `viss.him` vehicle HIM: VSS 6.1, five Occupant trees, Server, VSS type tree | `server/vissv2server/viss.him` |
| `VssVehicle.cvt`, `VssVehicleScaling.json` feeder conversion data for VSS 6.1 | `feeder/feeder-template/feederv4/` |
| `ammDemoTrip.json` the Ford trip ending in a crash | `feeder/feeder-template/feederv4/` |

The CVED tree is not on the vehicle server. The Crash Monitor Agent only needs the CVED data point names, which it
holds in `cma/cvedmap.go`. The CVED tree (v0.3.1) is managed by the cloud server, see `../cloud/`.

The trips do not contain the occupant data that the Occupant Manager writes (`Occupant1.Identification.*`,
`Occupant1.Position.SeatPosition.*`, `Vehicle.Occupant.Count`), so that a trip does not overwrite it. They still
play `Occupant1.Position.SeatLayout.*`, which the manager does not write. They hold one value per step also for speed,
acceleration and roll rate: the Crash Monitor Agent builds the time series from the values it reads.

## Crash Monitor Agent

The agent subscribes to `Vehicle.Safety.Airbag.IsReleased` on the vehicle server. While it waits it reads, every
500 ms, the data that the two emergency messages need. When the airbag is released it sends the critical message and
then the context message to the cloud server (one HTTP POST each, see `cma/cvedmap.go` for the data points) and exits.
It exits with an error code if a message cannot be delivered, after three attempts.

- The occupants are selected with `Vehicle.Occupant.Count`: the data of `Occupant1` to `OccupantN` is sent, as
  `CVED...Occupants.Occupant1` to `OccupantN`.
- The time series (`CrashPulse.TimeSeries.*`) are the last three values read of the speed, longitudinal acceleration and
  roll rate. They are kept in a ring buffer of three values, and a value that is read twice (same time stamp) is stored
  once.
- All CVED data points that the agent writes must be writable (`rw`) in the CVED tree of the cloud server.
  `cma/cma_test.go` checks every data point against the CVED, VSS and Occupant binary trees in the forest directories.

Changes compared to the CMA of the previous demo, to share with Ford:
- the cloud server URL is read from `CMA_CLOUD_URL` (default `http://0.0.0.0:8888` as in the original), so the agent can
  reach the `vissr-cloud` container;
- the data point mapping is for CVED v0.3.1, and the occupant data is read for the occupants that exist;
- the time series are built by the agent from the values it reads, the feeder trip data is no longer modified to hold
  a JSON array;
- a get response without a data point, or with the in-line error "Data-not-available", is skipped instead of panicking
  (it happens while the vehicle feeder is starting);
- the critical message also carries `CVED.AutomatedCrashNotification.CrashIncident.IncidentDateTime`, the timestamp of
  the airbag event on the vehicle server, so the receiver can measure the end-to-end latency;
- the agent no longer sends `CrashVehicle.Token`, as there is no such data point in CVED v0.3.1.
