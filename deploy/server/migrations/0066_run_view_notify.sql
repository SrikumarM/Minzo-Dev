-- SPDX-License-Identifier: Apache-2.0

-- Notify mz_run_view with a run's id whenever anything the run page shows changes, so the page
-- re-reads the run on an event instead of polling it every 3 s (GET /api/runs/{id}/events).
--
-- This is a channel of its own, not mz_run: mz_run wakes the scheduler, which must not reconcile a
-- run on every step and artifact. Postgres folds identical notifications of one transaction into
-- one, so a statement that touches many rows of one run sends one notification.

CREATE FUNCTION mz_run_view_notify() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
	r record;
	run bigint;
BEGIN
	IF TG_OP = 'DELETE' THEN
		r := OLD;
	ELSE
		r := NEW;
	END IF;
	CASE TG_TABLE_NAME
	WHEN 'runs' THEN
		run := r.id;
	WHEN 'timeline' THEN
		SELECT d.run_id INTO run FROM dispatches d WHERE d.id = r.dispatch_id;
	WHEN 'approval_decisions' THEN
		SELECT a.run_id INTO run FROM approvals a WHERE a.id = r.approval_id;
	ELSE
		run := r.run_id;
	END CASE;
	IF run IS NOT NULL THEN
		PERFORM pg_notify('mz_run_view', run::text);
	END IF;
	RETURN NULL;
END
$$;

CREATE TRIGGER runs_mz_run_view AFTER INSERT OR UPDATE OR DELETE ON runs
	FOR EACH ROW EXECUTE FUNCTION mz_run_view_notify();
CREATE TRIGGER run_stages_mz_run_view AFTER INSERT OR UPDATE OR DELETE ON run_stages
	FOR EACH ROW EXECUTE FUNCTION mz_run_view_notify();
CREATE TRIGGER run_jobs_mz_run_view AFTER INSERT OR UPDATE OR DELETE ON run_jobs
	FOR EACH ROW EXECUTE FUNCTION mz_run_view_notify();
CREATE TRIGGER dispatches_mz_run_view AFTER INSERT OR UPDATE OR DELETE ON dispatches
	FOR EACH ROW EXECUTE FUNCTION mz_run_view_notify();
CREATE TRIGGER timeline_mz_run_view AFTER INSERT OR UPDATE ON timeline
	FOR EACH ROW EXECUTE FUNCTION mz_run_view_notify();
CREATE TRIGGER approvals_mz_run_view AFTER INSERT OR UPDATE OR DELETE ON approvals
	FOR EACH ROW EXECUTE FUNCTION mz_run_view_notify();
CREATE TRIGGER approval_decisions_mz_run_view AFTER INSERT OR UPDATE ON approval_decisions
	FOR EACH ROW EXECUTE FUNCTION mz_run_view_notify();
CREATE TRIGGER run_leases_mz_run_view AFTER INSERT OR UPDATE OR DELETE ON run_leases
	FOR EACH ROW EXECUTE FUNCTION mz_run_view_notify();
CREATE TRIGGER artifacts_mz_run_view AFTER INSERT OR UPDATE OR DELETE ON artifacts
	FOR EACH ROW EXECUTE FUNCTION mz_run_view_notify();
CREATE TRIGGER environment_locks_mz_run_view AFTER INSERT OR UPDATE OR DELETE ON environment_locks
	FOR EACH ROW EXECUTE FUNCTION mz_run_view_notify();
