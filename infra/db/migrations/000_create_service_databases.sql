-- Ensure isolated service databases exist on fresh PostgreSQL initialization.
-- Runs inside docker-entrypoint-initdb.d before 001_initial_schema.sql.
SELECT 'CREATE DATABASE fde_ops'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'fde_ops')\gexec

SELECT 'CREATE DATABASE fde_hub'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'fde_hub')\gexec
