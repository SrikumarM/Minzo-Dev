-- SPDX-License-Identifier: Apache-2.0

-- Move the LISTEN/NOTIFY channels, the notify function and its triggers off the ci_ prefix, which
-- came from the name this project carried before AgentHall.
--
-- This is a migration rather than an edit of 0002, 0004 and 0013 because the mismatch it would
-- otherwise leave is silent: a server listening on mz_dispatch while the trigger still notifies
-- ci_dispatch loses every wake-up and falls back to the long poll's own timeout, which is slower
-- but never an error. Nothing would report it.
--
-- A trigger binds to its function by OID, so renaming the function leaves all five triggers wired
-- to it and only their own names have to follow.

CREATE OR REPLACE FUNCTION dispatches_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	PERFORM pg_notify('mz_dispatch', NEW.pool_id::text);
	RETURN NULL;
END
$$;

CREATE OR REPLACE FUNCTION ci_run_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF TG_TABLE_NAME = 'runs' THEN
		PERFORM pg_notify('mz_run', NEW.id::text);
	ELSE
		PERFORM pg_notify('mz_run', NEW.run_id::text);
	END IF;
	RETURN NULL;
END
$$;
ALTER FUNCTION ci_run_notify() RENAME TO mz_run_notify;

ALTER TRIGGER dispatches_ci_run ON dispatches RENAME TO dispatches_mz_run;
ALTER TRIGGER runs_ci_run_insert ON runs RENAME TO runs_mz_run_insert;
ALTER TRIGGER runs_ci_run_update ON runs RENAME TO runs_mz_run_update;
ALTER TRIGGER runs_ci_run_attempt ON runs RENAME TO runs_mz_run_attempt;
ALTER TRIGGER run_stages_ci_run ON run_stages RENAME TO run_stages_mz_run;
