#!/usr/bin/env sh
set -eu

echo "Starting database container..."
docker compose up -d database >/dev/null

echo "Applying SQL migrations inside database container..."
docker compose exec -T database sh -lc '
set -eu

files=$(find /migrations -maxdepth 1 -type f -name "*.up.sql" | sort)
if [ -z "$files" ]; then
  echo "No .up.sql migration files found under /migrations"
  exit 0
fi

for f in $files; do
  echo "Running migration: $f"
  psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f "$f"
done
'

echo "Migrations applied successfully."
