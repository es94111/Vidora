-- Vidora on Supabase: close Data API (PostgREST) access to Vidora's tables.
--
-- Why: Vidora creates its tables in the public schema. Supabase exposes the
-- public schema through its Data API, and the default privileges let the
-- anon and authenticated API roles reach newly created tables. Anyone who
-- obtains the project's anon/publishable key could then bypass Vidora's own
-- authentication and read or write the tables directly.
--
-- When: run this once in the Supabase Dashboard -> SQL Editor, as the
-- postgres role, AFTER Vidora has started once and created its schema.
-- It is safe to re-run. Vidora itself connects as the postgres database
-- user (not anon/authenticated), so its access is unaffected.
--
-- Note: Vidora schema upgrades add new tables over time. The default
-- privilege statements at the bottom cover tables created later by the
-- same role that runs this script (postgres), which is the role Vidora
-- uses to create its tables.

revoke all on all tables in schema public from anon, authenticated;
revoke all on all sequences in schema public from anon, authenticated;
revoke all on all functions in schema public from anon, authenticated;

alter default privileges in schema public revoke all on tables from anon, authenticated;
alter default privileges in schema public revoke all on sequences from anon, authenticated;
alter default privileges in schema public revoke all on functions from anon, authenticated;
