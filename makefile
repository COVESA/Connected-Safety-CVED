DB ?= local
SCENARIO ?= all
SIMULATE_OCCUPANTS ?= false
OCCUPANT_MGR_URL ?= http://localhost:8090/occupant
SCENARIOS := $(basename $(notdir $(wildcard infra/vissr/vehicle/trips/*.json)))

COMPOSE_FILES := -f docker-compose.yml
ifeq ($(DB),local)
COMPOSE_FILES += -f docker-compose.local.yml
endif
COMPOSE := docker compose $(COMPOSE_FILES)
ALL_COMPOSE := docker compose -f docker-compose.yml -f docker-compose.local.yml

.PHONY: help start crash occupants reset status logs stop clean

help:
	@echo "make start [DB=atlas]         build and start the demo, ready for occupant registration (DB=local: MongoDB in a container)"
	@echo "make crash [SCENARIO=<name>] [SIMULATE_OCCUPANTS=true]"
	@echo "                              replay a crash while preserving registered occupants: all (default), ammDemoTrip, $(SCENARIOS)"
	@echo "make occupants [SCENARIO=<name>]"
	@echo "                              simulate the License Id Reader to register occupants (default: ammDemoTrip)"
	@echo "make reset                    delete the alerts and crash documents"
	@echo "make status | logs | stop | clean"

start:
ifeq ($(DB),atlas)
	@grep -q '^MONGODB_URI=..*' .env 2>/dev/null || (echo "Set MONGODB_URI in .env for DB=atlas" && exit 1)
endif
	$(COMPOSE) up -d --build
	@echo "RTIC 911: http://localhost:5050 — register occupants (mValid or 'make occupants'), then run 'make crash'"

# Replays a trip inside the running vissr-vehicle container without recreating it, so occupants and
# their JWTs registered via the Occupant Manager stay intact across replays.
# Every crash gets a new incident id, so it is a new alert in RTIC 911.
crash:
	@for trip in $(if $(filter all,$(SCENARIO)),$(SCENARIOS),$(SCENARIO)); do \
		echo "Crash scenario: $$trip"; \
		trip_file="/app/feeder/feeder-template/feederv4/trips/$$trip.json"; \
		[ "$$trip" = "ammDemoTrip" ] && trip_file="/app/feeder/feeder-template/feederv4/ammDemoTrip.json"; \
		if [ "$(SIMULATE_OCCUPANTS)" = "true" ]; then \
			python3 infra/vissr/vehicle/simulate-occupants.py "$$trip" --url "$(OCCUPANT_MGR_URL)" || exit 1; \
		fi; \
		$(COMPOSE) exec -T vissr-vehicle /app/tripplayer -reset-airbag || exit 1; \
		$(COMPOSE) up -d --no-deps --force-recreate crash-agent > /dev/null 2>&1 || exit 1; \
		sleep 2; \
		$(COMPOSE) exec -T vissr-vehicle /app/tripplayer -trip "$$trip_file" || exit 1; \
		$(COMPOSE) wait crash-agent > /dev/null || exit 1; \
	done
	@echo "Done, watch http://localhost:5050"

# simulate the License Id Reader tablet by posting scenario occupants to the Occupant Manager
occupants:
	@scenario="$(if $(filter all,$(SCENARIO)),ammDemoTrip,$(SCENARIO))"; \
	python3 infra/vissr/vehicle/simulate-occupants.py "$$scenario" --url "$(OCCUPANT_MGR_URL)"

reset:
	$(COMPOSE) exec rtic911 node scripts/reset.mjs

status:
	$(COMPOSE) ps -a

logs:
	$(COMPOSE) logs -f

stop:
	$(ALL_COMPOSE) down

clean:
	$(ALL_COMPOSE) down -v --rmi local
