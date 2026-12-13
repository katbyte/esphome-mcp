#!/usr/bin/env bash
#
# Bring up a throwaway ESPHome dashboard in Docker with pretend devices beside it, and a Home Assistant when asked, and print the environment the
# live test suites need.
#
#   eval "$(.scripts/testenv.sh up)"   # start, export ESPHOME_*
#   .scripts/testenv.sh down           # stop and remove everything
#   .scripts/testenv.sh logs           # what the containers wrote about themselves
#
# This script only does what esphome-mcp cannot: write the configs the dashboard starts with, build and run the pretend devices, and start the
# containers. Everything after that is the test suites' job, through the client and the tools, so those are exercised rather than bypassed.
#
# The pretend devices are ESPHome's own, built to run as programs on the test machine, so each speaks the real device API:
#
# Each device that runs is reached by the suites on a port of its own after Home Assistant's.
#
#   desk    runs; sound
#   porch   runs; no API encryption, OTA with no password, logs everything
#   shed    an ESP32 that never comes online; a Wi-Fi password written in, a hotspot and OTA with no password, a web server with no sign-in
#   broken  a config that does not validate
#
# With ESPHOME_TEST_HOME_ASSISTANT=true a Home Assistant starts beside them, owned and with a token, for the suites to add desk and porch to.
#
# Nothing here is reachable from another machine: every port is published on 127.0.0.1 only.

set -euo pipefail

# pinned to the release the client is generated from (api-defs): ESPHome 2026.11.3 ships Device Builder 1.28.2
IMAGE="${ESPHOME_TEST_IMAGE:-ghcr.io/esphome/esphome:2026.11.3}"
HA_IMAGE="${ESPHOME_TEST_HA_IMAGE:-ghcr.io/home-assistant/home-assistant:2026.12.1}"
PORT="${ESPHOME_TEST_PORT:-16052}"
HA_PORT="${ESPHOME_TEST_HA_PORT:-$((PORT + 1))}"
NAME="${ESPHOME_TEST_CONTAINER:-esphome-mcp-test}"
HA="${NAME}-ha"
NETWORK="${NAME}-net"
WITH_HA="${ESPHOME_TEST_HOME_ASSISTANT:-false}"
# not TMPDIR: on macOS that is /var/folders/..., which Docker Desktop and Colima do not share by default, and the bind mounts come up empty
DATA="${ESPHOME_TEST_DATA:-${HOME}/.cache/esphome-mcp/testenv/default}"
URL="http://127.0.0.1:${PORT}"
HA_URL="http://127.0.0.1:${HA_PORT}"
# the dashboard's sign-in, and Home Assistant's owner: strings nothing else here is called, so a suite that finds one in an answer knows it leaked
USERNAME="suite-admin"
PASSWORD="a-dashb0ard-passw0rd-for-the-suites"
HA_USERNAME="suite-owner"
HA_PASSWORD="an-0wner-passw0rd-for-the-suites"
# the devices that run, each in a container named for it
RUNNING=(desk porch)
DEVICES=()
for d in "${RUNNING[@]}"; do DEVICES+=("${NAME}-${d}"); done

log() { echo "==> $*" >&2; }

# configs writes the dashboard's config folder: the four devices and the secrets they use. KEY is desk's API encryption key.
configs() {
  local key=$1
  mkdir -p "${DATA}/config"

  cat > "${DATA}/config/secrets.yaml" <<EOF
# written by esphome-mcp's .scripts/testenv.sh for a throwaway dashboard
wifi_ssid: suite-network
wifi_password: suite-wifi-passw0rd
desk_api_key: "${key}"
# defined and used by nothing
unused_secret: never-used
EOF

  cat > "${DATA}/config/desk.yaml" <<EOF
esphome:
  name: desk
  friendly_name: Desk
  on_boot:
    then:
      - logger.log: Desk started

host:
  mac_address: "02:00:00:00:0d:01"
  use_address: ${NAME}-desk

logger:

api:
  encryption:
    key: !secret desk_api_key

sensor:
  - platform: template
    name: Temperature
    lambda: return 21.5;
    update_interval: 10s

binary_sensor:
  - platform: status
    name: Status
EOF

  cat > "${DATA}/config/porch.yaml" <<EOF
esphome:
  name: porch
  friendly_name: Porch

host:
  mac_address: "02:00:00:00:0d:02"
  use_address: ${NAME}-porch

logger:
  level: VERY_VERBOSE

api:

ota:
  - platform: esphome

binary_sensor:
  - platform: template
    name: Door
    lambda: return true;
  - platform: status
    name: Status
EOF

  cat > "${DATA}/config/shed.yaml" <<'EOF'
esphome:
  name: shed

esp32:
  board: esp32dev

logger:

wifi:
  ssid: !secret wifi_ssid
  password: shed-inline-passw0rd
  ap:
    ssid: Shed Fallback

captive_portal:

api:

ota:
  - platform: esphome

web_server:
  port: 80

switch:
  - platform: gpio
    name: Light
    pin: GPIO4
EOF

  cat > "${DATA}/config/broken.yaml" <<'EOF'
esphome:
  name: broken
  friendly_name: Broken

esp32:
  board: esp32dev

logger:
  level: NOT_A_LEVEL
EOF
}

# wait_for WHAT TRIES COMMAND
wait_for() {
  local what=$1 tries=$2 cmd=$3
  log "waiting for ${what}"
  for _ in $(seq "$tries"); do
    if eval "$cmd" >/dev/null 2>&1; then return 0; fi
    sleep 2
  done
  echo "timed out waiting for ${what}" >&2
  logs
  return 1
}

# field NAME reads one text field out of the JSON on stdin.
field() {
  python3 -c 'import json, sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1"
}

# ha_configuration writes the file Home Assistant starts from: what a new install loads, and nothing of ESPHome, which the suites add.
ha_configuration() {
  mkdir -p "${DATA}/ha"
  cat > "${DATA}/ha/configuration.yaml" <<'EOF'
# written by esphome-mcp's .scripts/testenv.sh for a throwaway server
homeassistant:
  name: esphome-mcp test
  time_zone: UTC
  country: CA
  unit_system: metric

default_config:

logger:
  default: warning
EOF
}

# onboard answers what a new Home Assistant asks whoever opens it first, and prints an access token for its owner, good for half an hour.
onboard() {
  local client="${HA_URL}/" code access
  code=$(curl -fsS -X POST "${HA_URL}/api/onboarding/users" -H 'Content-Type: application/json' \
    -d "{\"client_id\":\"${client}\",\"name\":\"Suite Owner\",\"username\":\"${HA_USERNAME}\",\"password\":\"${HA_PASSWORD}\",\"language\":\"en\"}" | field auth_code)
  access=$(curl -fsS -X POST "${HA_URL}/auth/token" -d "grant_type=authorization_code&code=${code}&client_id=${client}" | field access_token)

  curl -fsS -o /dev/null -X POST "${HA_URL}/api/onboarding/core_config" -H "Authorization: Bearer ${access}" -H 'Content-Type: application/json' -d '{}'
  curl -fsS -o /dev/null -X POST "${HA_URL}/api/onboarding/analytics" -H "Authorization: Bearer ${access}" -H 'Content-Type: application/json' -d '{}'
  curl -fsS -o /dev/null -X POST "${HA_URL}/api/onboarding/integration" -H "Authorization: Bearer ${access}" -H 'Content-Type: application/json' \
    -d "{\"client_id\":\"${client}\",\"redirect_uri\":\"${client}\"}"

  echo "$access"
}

# long_lived_token ACCESS trades the owner's access token for one that lasts the run. Home Assistant only makes one over its socket, so it is asked
# from inside the container, with the Python Home Assistant itself runs on.
long_lived_token() {
  docker exec -i -e "ACCESS=$1" "$HA" python3 - <<'EOF'
import asyncio, os, sys
import aiohttp


async def main():
    async with aiohttp.ClientSession() as session, session.ws_connect("http://127.0.0.1:8123/api/websocket") as ws:
        await ws.receive_json()
        await ws.send_json({"type": "auth", "access_token": os.environ["ACCESS"]})
        if (await ws.receive_json())["type"] != "auth_ok":
            sys.exit("the owner's access token was refused")
        await ws.send_json({"id": 1, "type": "auth/long_lived_access_token", "client_name": "esphome-mcp-test", "lifespan": 30})
        answer = await ws.receive_json()
        if not answer.get("success"):
            sys.exit(f"no long-lived token was made: {answer.get('error')}")
        print(answer["result"])


asyncio.run(main())
EOF
}

# logs prints what the containers wrote about themselves.
logs() {
  for c in "$NAME" "${DEVICES[@]}" "$HA"; do
    docker inspect "$c" >/dev/null 2>&1 || continue
    echo "==> docker logs ${c}" >&2
    docker logs "$c" 2>&1 | tail -40 >&2
  done
}

up() {
  command -v docker >/dev/null || { echo "docker is required" >&2; exit 1; }
  command -v python3 >/dev/null || { echo "python3 is required" >&2; exit 1; }
  [ "$WITH_HA" != "true" ] || command -v curl >/dev/null || { echo "curl is required" >&2; exit 1; }

  down >/dev/null 2>&1 || true
  local key
  key=$(python3 -c 'import base64, os; print(base64.b64encode(os.urandom(32)).decode())')
  configs "$key"

  docker network create "$NETWORK" >/dev/null

  # a folder removed and made again a moment ago is not always there yet for a container, on a Mac
  wait_for "the containers to see the configs" 15 "docker run --rm --entrypoint test -v '${DATA}/config:/config:ro' '${IMAGE}' -f /config/desk.yaml"

  for d in "${RUNNING[@]}"; do
    log "building the pretend device ${d}"
    docker run --rm -v "${DATA}/config:/config" "$IMAGE" compile "/config/${d}.yaml" >&2
  done

  # reached by the dashboard and Home Assistant on the containers' own network, and by the suites on the port after Home Assistant's
  local port=$((HA_PORT + 1))
  for d in "${RUNNING[@]}"; do
    log "starting the pretend device ${d} as ${NAME}-${d} on ${port}"
    # --no-healthcheck: the image's check asks for a dashboard, which a device does not serve, and would show it unhealthy
    docker run -d --name "${NAME}-${d}" --network "$NETWORK" --no-healthcheck -p "127.0.0.1:${port}:6053" -v "${DATA}/config:/config:ro" \
      --entrypoint "/config/.esphome/build/${d}/.pioenvs/${d}/program" "$IMAGE" >/dev/null
    port=$((port + 1))
  done

  log "starting ${IMAGE} as ${NAME} on ${PORT}"
  docker run -d --name "$NAME" --network "$NETWORK" -p "127.0.0.1:${PORT}:6052" \
    -e "ESPHOME_USERNAME=${USERNAME}" -e "ESPHOME_PASSWORD=${PASSWORD}" -v "${DATA}/config:/config" "$IMAGE" >/dev/null
  wait_for "the dashboard" 60 "docker logs '${NAME}' 2>&1 | grep -q 'Device Builder ready'"

  if [ "$WITH_HA" = "true" ]; then
    ha_configuration
    log "starting ${HA_IMAGE} as ${HA} on ${HA_PORT}"
    docker run -d --name "$HA" --network "$NETWORK" -p "127.0.0.1:${HA_PORT}:8123" -e "TZ=Etc/UTC" -v "${DATA}/ha:/config" "$HA_IMAGE" >/dev/null
    wait_for "Home Assistant to ask who its owner is" 90 "curl -fsS ${HA_URL}/api/onboarding"
    local access token
    access=$(onboard)
    wait_for "Home Assistant to be running" 90 "curl -fsS -H 'Authorization: Bearer ${access}' ${HA_URL}/api/config | grep -q '\"state\":\"RUNNING\"'"
    token=$(long_lived_token "$access")
    echo "export ESPHOME_HOME_ASSISTANT_SERVER='${HA_URL}'"
    echo "export ESPHOME_HOME_ASSISTANT_TOKEN='${token}'"
  fi

  # consumed with eval "$(.scripts/testenv.sh up)"
  echo "export ESPHOME_SERVER='${URL}'"
  echo "export ESPHOME_USERNAME='${USERNAME}'"
  echo "export ESPHOME_PASSWORD='${PASSWORD}'"
  echo "export ESPHOME_TEST_CONTAINER='${NAME}'"
  echo "export ESPHOME_TEST_DATA='${DATA}'"
  # where the suites reach the devices that run
  echo "export ESPHOME_TEST_DESK='127.0.0.1:$((HA_PORT + 1))'"
  echo "export ESPHOME_TEST_PORCH='127.0.0.1:$((HA_PORT + 2))'"
  # where the dashboard and Home Assistant reach them, and desk's key, for a suite to add them to Home Assistant
  echo "export ESPHOME_TEST_DESK_INSIDE='${NAME}-desk:6053'"
  echo "export ESPHOME_TEST_PORCH_INSIDE='${NAME}-porch:6053'"
  echo "export ESPHOME_TEST_DESK_KEY='${key}'"
}

down() {
  log "removing ${NAME}"
  docker rm -f "$NAME" "$HA" "${DEVICES[@]}" >/dev/null 2>&1 || true
  docker network rm "$NETWORK" >/dev/null 2>&1 || true
  # the containers write their files as root, which a plain rm on Linux cannot remove
  if [ -d "$DATA" ]; then
    docker run --rm --entrypoint sh -v "${DATA}:/data" "$IMAGE" -c 'rm -rf /data/config /data/ha' >/dev/null 2>&1 || true
    rm -rf "$DATA" 2>/dev/null || true
  fi
}

case "${1:-up}" in
  up) up ;;
  down) down ;;
  logs) logs ;;
  *) echo "usage: $0 [up|down|logs]" >&2; exit 1 ;;
esac
