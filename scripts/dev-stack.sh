#!/usr/bin/env bash
# One-click local stack launcher for FDE Studio Go backends + Docker Postgres/Redis.
# Usage:
#   scripts/dev-stack.sh start
#   scripts/dev-stack.sh status
#   scripts/dev-stack.sh stop

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STACK_DIR="${FDE_STACK_DIR:-/tmp/fde-stack}"
BIN_DIR="${STACK_DIR}/bin"
PID_DIR="${STACK_DIR}/pids"
LOG_DIR="${STACK_DIR}/logs"

if [[ -t 1 ]]; then
  C_RED='\033[0;31m'
  C_GREEN='\033[0;32m'
  C_YELLOW='\033[0;33m'
  C_BLUE='\033[0;34m'
  C_BOLD='\033[1m'
  C_RESET='\033[0m'
else
  C_RED='' C_GREEN='' C_YELLOW='' C_BLUE='' C_BOLD='' C_RESET=''
fi

info() { printf "${C_BLUE}[INFO]${C_RESET} %s\n" "$*"; }
ok()   { printf "${C_GREEN}[ OK ]${C_RESET} %s\n" "$*"; }
warn() { printf "${C_YELLOW}[WARN]${C_RESET} %s\n" "$*"; }
err()  { printf "${C_RED}[FAIL]${C_RESET} %s\n" "$*" >&2; }

load_dotenv() {
  local env_file="${ROOT_DIR}/.env"
  [[ -f "${env_file}" ]] || return 0
  while IFS= read -r raw_line || [[ -n "${raw_line}" ]]; do
    local line="${raw_line#"${raw_line%%[![:space:]]*}"}"
    [[ -z "${line}" || "${line}" == \#* ]] && continue
    line="${line#export }"
    [[ "${line}" == *=* ]] || continue
    local key="${line%%=*}"
    local val="${line#*=}"
    key="${key%"${key##*[![:space:]]}"}"
    val="${val#"${val%%[![:space:]]*}"}"
    val="${val%"${val##*[![:space:]]}"}"
    val="${val#\"}" ; val="${val%\"}"
    val="${val#\'}" ; val="${val%\'}"
    if [[ -z "${!key+x}" ]]; then
      export "${key}=${val}"
    fi
  done < "${env_file}"
}

detect_docker_port() {
  local container="$1"
  local internal_port="$2"
  local fallback="$3"
  local mapped=""
  if command -v docker >/dev/null 2>&1; then
    mapped="$(docker port "${container}" "${internal_port}/tcp" 2>/dev/null | head -n 1 | awk -F: '{print $NF}' || true)"
  fi
  if [[ -n "${mapped}" ]]; then
    echo "${mapped}"
  else
    echo "${fallback}"
  fi
}

is_pid_running() {
  local pid="$1"
  [[ -n "${pid}" && "${pid}" =~ ^[0-9]+$ ]] && kill -0 "${pid}" 2>/dev/null
}

read_pid() {
  local name="$1"
  local pid_file="${PID_DIR}/${name}.pid"
  if [[ -f "${pid_file}" ]]; then
    tr -d '[:space:]' < "${pid_file}"
  fi
}

ensure_docker_infra() {
  if ! command -v docker >/dev/null 2>&1; then
    err "docker CLI not found in PATH"
    exit 1
  fi
  info "Ensuring Docker Postgres (fde-postgres) and Redis (fde-redis) are running..."
  (cd "${ROOT_DIR}" && docker compose up -d postgres redis)

  local pg_user="${POSTGRES_USER:-fde}"
  local pg_db="${POSTGRES_DB:-fde_studio}"

  local i
  for i in $(seq 1 30); do
    if docker exec fde-postgres pg_isready -U "${pg_user}" -d "${pg_db}" >/dev/null 2>&1; then
      break
    fi
    if [[ "${i}" -eq 30 ]]; then
      err "Timed out waiting for fde-postgres to become ready"
      exit 1
    fi
    sleep 1
  done
  ok "Docker fde-postgres is healthy"

  for i in $(seq 1 20); do
    if docker exec fde-redis redis-cli ping 2>/dev/null | grep -q "PONG"; then
      break
    fi
    if [[ "${i}" -eq 20 ]]; then
      err "Timed out waiting for fde-redis to become ready"
      exit 1
    fi
    sleep 1
  done
  ok "Docker fde-redis is healthy"
}

ensure_databases_and_seed() {
  local pg_user="$1"
  local pg_pass="$2"
  local pg_port="$3"
  local agent_db="$4"

  local db
  for db in fde_ops fde_hub "${agent_db}"; do
    if ! docker exec fde-postgres psql -U "${pg_user}" -d postgres -tAc "SELECT 1 FROM pg_database WHERE datname='${db}'" | grep -q 1; then
      info "Creating database ${db}..."
      docker exec fde-postgres psql -U "${pg_user}" -d postgres -c "CREATE DATABASE \"${db}\";" >/dev/null
    fi
  done

  local ops_dsn="postgresql://${pg_user}:${pg_pass}@127.0.0.1:${pg_port}/fde_ops?sslmode=disable"
  local hub_dsn="postgresql://${pg_user}:${pg_pass}@127.0.0.1:${pg_port}/fde_hub?sslmode=disable"

  local user_count="0"
  if docker exec fde-postgres psql -U "${pg_user}" -d fde_hub -tAc "SELECT to_regclass('public.users') IS NOT NULL" 2>/dev/null | grep -q "t"; then
    user_count="$(docker exec fde-postgres psql -U "${pg_user}" -d fde_hub -tAc "SELECT COUNT(*) FROM users" 2>/dev/null | tr -d '[:space:]' || echo "0")"
  fi
  if [[ "${user_count}" == "0" ]]; then
    info "Seeding initial dev accounts into fde_ops and fde_hub..."
    PLATFORM_OPS_DATABASE_URL="${ops_dsn}" \
    HUB_DATABASE_URL="${hub_dsn}" \
    PLATFORM_MASTER_KEY_HEX="${PLATFORM_MASTER_KEY_HEX:-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef}" \
    bash "${ROOT_DIR}/scripts/seed-dev.sh" >/dev/null
    ok "Seeded dev accounts (admin / test1@qq.com)"
  fi
}

wait_for_healthz() {
  local name="$1"
  local url="$2"
  local log_file="${LOG_DIR}/${name}.log"
  local pid_file="${PID_DIR}/${name}.pid"
  local pid=""
  pid="$(read_pid "${name}")"

  local i
  for i in $(seq 1 40); do
    if curl -fsS --max-time 2 "${url}" >/dev/null 2>&1; then
      ok "${name} healthy at ${url} (pid=${pid})"
      return 0
    fi
    if [[ -n "${pid}" ]] && ! is_pid_running "${pid}"; then
      err "${name} exited prematurely before passing ${url}. Last log lines:"
      tail -n 30 "${log_file}" >&2 || true
      rm -f "${pid_file}"
      return 1
    fi
    sleep 0.5
  done
  err "Timed out waiting for ${name} health check at ${url}. Last log lines:"
  tail -n 30 "${log_file}" >&2 || true
  return 1
}

start_service() {
  local name="$1"
  local binary="$2"
  local health_url="$3"
  shift 3

  local existing_pid
  existing_pid="$(read_pid "${name}")"
  if is_pid_running "${existing_pid}"; then
    if curl -fsS --max-time 2 "${health_url}" >/dev/null 2>&1; then
      ok "${name} already running (pid=${existing_pid}, ${health_url})"
      return 0
    fi
    warn "${name} pid=${existing_pid} not healthy; restarting..."
    kill "${existing_pid}" 2>/dev/null || true
    sleep 1
  fi
  rm -f "${PID_DIR}/${name}.pid"

  local log_file="${LOG_DIR}/${name}.log"
  : > "${log_file}"
  env "$@" nohup "${binary}" >> "${log_file}" 2>&1 &
  local new_pid=$!
  echo "${new_pid}" > "${PID_DIR}/${name}.pid"
  wait_for_healthz "${name}" "${health_url}"
}

cmd_start() {
  load_dotenv
  mkdir -p "${BIN_DIR}" "${PID_DIR}" "${LOG_DIR}"
  ensure_docker_infra

  local pg_user="${POSTGRES_USER:-fde}"
  local pg_pass="${POSTGRES_PASSWORD:-fde_dev_password}"
  local pg_port
  pg_port="$(detect_docker_port fde-postgres 5432 "${POSTGRES_PORT:-5432}")"
  local redis_port
  redis_port="$(detect_docker_port fde-redis 6379 "${REDIS_PORT:-6379}")"
  local agent_db="${AGENT_PG_DB:-fde_studio}"

  ensure_databases_and_seed "${pg_user}" "${pg_pass}" "${pg_port}" "${agent_db}"

  local ops_dsn="postgresql://${pg_user}:${pg_pass}@127.0.0.1:${pg_port}/fde_ops?sslmode=disable"
  local hub_dsn="postgresql://${pg_user}:${pg_pass}@127.0.0.1:${pg_port}/fde_hub?sslmode=disable"
  local agent_dsn="${AGENT_DATABASE_URL:-postgresql://${pg_user}:${pg_pass}@127.0.0.1:${pg_port}/${agent_db}?sslmode=disable}"
  local redis_url="${HUB_REDIS_URL:-redis://127.0.0.1:${redis_port}/0}"
  local shared_secret="${OPS_HUB_SHARED_SECRET:-fde-dev-ops-hub-shared-secret}"
  local master_key="${PLATFORM_MASTER_KEY_HEX:-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef}"
  local session_kek="${AGENT_SESSION_KEK_BASE64:-MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=}"

  info "Building Go backend binaries into ${BIN_DIR}..."
  (cd "${ROOT_DIR}/platform-ops/server" && go build -o "${BIN_DIR}/platform-ops" ./cmd/platform-ops)
  (cd "${ROOT_DIR}/hub" && go build -o "${BIN_DIR}/hub" ./cmd/hub)
  (cd "${ROOT_DIR}/agent-web/server" && go build -o "${BIN_DIR}/agent-web" ./cmd/agent-web)

  local has_studioserver=0
  if [[ -d "${ROOT_DIR}/hub/cmd/studioserver" ]]; then
    (cd "${ROOT_DIR}/hub" && go build -o "${BIN_DIR}/studioserver" ./cmd/studioserver)
    has_studioserver=1
  elif [[ -x "${BIN_DIR}/studioserver" ]]; then
    has_studioserver=1
  else
    warn "hub/cmd/studioserver not present and ${BIN_DIR}/studioserver not built yet; skipping studioserver."
  fi

  info "Starting FDE Studio Go services..."
  start_service "platform-ops" "${BIN_DIR}/platform-ops" "http://127.0.0.1:8091/healthz" \
    "PLATFORM_OPS_ADDR=:8091" \
    "PLATFORM_OPS_ENV=dev" \
    "PLATFORM_OPS_DATABASE_URL=${ops_dsn}" \
    "PLATFORM_MASTER_KEY_HEX=${master_key}" \
    "HUB_INTERNAL_URL=http://127.0.0.1:8090" \
    "OPS_HUB_SHARED_SECRET=${shared_secret}"

  start_service "hub" "${BIN_DIR}/hub" "http://127.0.0.1:8090/healthz" \
    "HUB_ENV=dev" \
    "HUB_LISTEN_ADDR=:8090" \
    "HUB_BASE_URL=http://127.0.0.1:8090" \
    "HUB_DATABASE_URL=${hub_dsn}" \
    "HUB_REDIS_URL=${redis_url}" \
    "OPS_INTERNAL_URL=http://127.0.0.1:8091" \
    "OPS_HUB_SHARED_SECRET=${shared_secret}" \
    "HUB_ADMIN_TOKEN=${HUB_ADMIN_TOKEN:-hub-admin-dev-token}" \
    "HUB_OPERATOR_TOKEN=${HUB_OPERATOR_TOKEN:-hub-operator-dev-token}"

  start_service "agent-web" "${BIN_DIR}/agent-web" "http://127.0.0.1:8092/healthz" \
    "AGENT_ENV=dev" \
    "AGENT_WEB_ADDR=:8092" \
    "AGENT_DATABASE_URL=${agent_dsn}" \
    "AGENT_SESSION_KEK_BASE64=${session_kek}" \
    "HUB_BASE_URL=http://127.0.0.1:8090"

  if [[ "${has_studioserver}" -eq 1 ]]; then
    start_service "studioserver" "${BIN_DIR}/studioserver" "http://127.0.0.1:8093/healthz" \
      "STUDIO_SERVER_ADDR=127.0.0.1:8093" \
      "STUDIO_ALLOWED_ROOT=${STUDIO_ALLOWED_ROOT:-${ROOT_DIR}}"
  fi

  printf "\n${C_BOLD}${C_GREEN}FDE Studio dev stack is UP.${C_RESET} Logs & PIDs: %s\n" "${STACK_DIR}"
}

cmd_stop() {
  local svc
  for svc in studioserver agent-web hub platform-ops; do
    local pid_file="${PID_DIR}/${svc}.pid"
    local pid
    pid="$(read_pid "${svc}")"
    if [[ -z "${pid}" ]]; then
      info "${svc}: not running (no pid file)"
      continue
    fi
    if is_pid_running "${pid}"; then
      info "Stopping ${svc} (pid=${pid})..."
      kill "${pid}" 2>/dev/null || true
      local i
      for i in $(seq 1 10); do
        if ! is_pid_running "${pid}"; then
          break
        fi
        sleep 0.5
      done
      if is_pid_running "${pid}"; then
        warn "${svc} (pid=${pid}) did not exit gracefully; sending SIGKILL"
        kill -9 "${pid}" 2>/dev/null || true
      fi
      ok "${svc} stopped"
    else
      info "${svc}: cleaned stale pid file (${pid})"
    fi
    rm -f "${pid_file}"
  done
}

check_service_status() {
  local name="$1"
  local url="$2"
  local pid
  pid="$(read_pid "${name}")"
  local health="down"
  if curl -fsS --max-time 2 "${url}" >/dev/null 2>&1; then
    health="healthy"
  fi
  if is_pid_running "${pid}" && [[ "${health}" == "healthy" ]]; then
    ok "$(printf '%-14s running (pid=%-7s) %s' "${name}" "${pid}" "${url}")"
  elif [[ "${health}" == "healthy" ]]; then
    warn "$(printf '%-14s healthy (unmanaged pid) %s' "${name}" "${url}")"
  elif is_pid_running "${pid}"; then
    warn "$(printf '%-14s running (pid=%-7s) UNHEALTHY %s' "${name}" "${pid}" "${url}")"
  else
    err "$(printf '%-14s stopped (%s)' "${name}" "${url}")"
  fi
}

cmd_status() {
  printf "${C_BOLD}=== Docker Infrastructure ===${C_RESET}\n"
  local container
  for container in fde-postgres fde-redis; do
    local st=""
    st="$(docker inspect --format '{{.State.Status}} ({{if .State.Health}}{{.State.Health.Status}}{{else}}no-healthcheck{{end}})' "${container}" 2>/dev/null || echo "not-running")"
    if [[ "${st}" == *"running"* ]]; then
      ok "$(printf '%-14s %s' "${container}" "${st}")"
    else
      err "$(printf '%-14s %s' "${container}" "${st}")"
    fi
  done

  printf "\n${C_BOLD}=== FDE Go Backends ===${C_RESET}\n"
  check_service_status "platform-ops" "http://127.0.0.1:8091/healthz"
  check_service_status "hub"          "http://127.0.0.1:8090/healthz"
  check_service_status "agent-web"    "http://127.0.0.1:8092/healthz"
  check_service_status "studioserver" "http://127.0.0.1:8093/healthz"
}

usage() {
  cat <<EOF
Usage: $(basename "$0") <start|stop|status>

Subcommands:
  start   Start Docker Postgres/Redis, build & start platform-ops, hub, agent-web, and studioserver.
  stop    Stop all Go backend processes managed under ${STACK_DIR}.
  status  Display Docker infra and Go backend health status.
EOF
}

case "${1:-}" in
  start)  cmd_start ;;
  stop)   cmd_stop ;;
  status) cmd_status ;;
  *)      usage >&2; exit 2 ;;
esac
