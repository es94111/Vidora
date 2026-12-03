-- Vidora on Supabase: close Data API (PostgREST) access to Vidora's tables.
--
-- Why: Vidora creates its tables in the public schema. Supabase exposes the
-- public schema through its Data API, and the default privileges let the
-- anon and authenticated API roles reach newly created tables. Anyone who
-- obtains the project's anon/publishable key could then bypass Vidora's own
-- authentication and read or write the tables directly.
--
-- Run in the Supabase Dashboard -> SQL Editor, as the postgres role.
-- It is safe to re-run, and Vidora itself connects as the postgres database
-- user (not anon/authenticated), so its access is unaffected.
--
-- Step A -- BEFORE THE FIRST STARTUP of Vidora against this project.
-- Change the default privileges first, so every table Vidora creates later
-- is born without API-role access. Waiting until after the tables exist
-- leaves a window where new tables carry the default anon/authenticated
-- grants. (Disabling the Data API in the Dashboard before first startup
-- closes the same window.)
-- Note: alter default privileges only affects objects created later by the
-- role running this script (postgres), which is the role Vidora uses to
-- create its tables, so future schema upgrades are covered too.

alter default privileges in schema public revoke all on tables from anon, authenticated;
alter default privileges in schema public revoke all on sequences from anon, authenticated;
alter default privileges in schema public revoke all on functions from anon, authenticated;

-- Step B -- only needed when the project has ALREADY been started once and
-- tables exist (created before step A ran): revoke the API roles' access to
-- those existing objects. On a fresh project this is a no-op.

revoke all on all tables in schema public from anon, authenticated;
revoke all on all sequences in schema public from anon, authenticated;
revoke all on all functions in schema public from anon, authenticated;
