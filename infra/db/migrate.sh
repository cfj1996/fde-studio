#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MIGRATIONS_DIR="${SCRIPT_DIR}/migrations"
CONTAINER_NAME="${POSTGRES_CONTAINER:-fde-postgres}"
PG_USER="${POSTGRES_USER:-fde}"
PG_DB="${POSTGRES_DB:-fde_studio}"

echo "Applying SQL migrations from ${MIGRATIONS_DIR} to container ${CONTAINER_NAME} (${PG_DB})..."
for sql_file in "${MIGRATIONS_DIR}"/*.sql; do
  [ -e "${sql_file}" ] || continue
  echo "  -> $(basename "${sql_file}")"
  docker exec -i "${CONTAINER_NAME}" psql -v ON_ERROR_STOP=1 -U "${PG_USER}" -d "${PG_DB}" < "${sql_file}"
done
echo "All migrations applied successfully."
