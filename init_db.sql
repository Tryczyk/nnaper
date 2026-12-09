-- Bootstrap required PostgreSQL extensions on fresh volume initialization.
-- All tables, indexes, and schema changes are managed by embedded goose migrations in migrations/*.sql.
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS btree_gist;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
