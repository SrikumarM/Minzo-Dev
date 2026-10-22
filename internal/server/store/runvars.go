// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/jackc/pgx/v5"
)

// RunVariable is a sealed secret variable a step of a dispatch set.
type RunVariable struct {
	StepName string // "": a step without a name
	Name     string
	IsOutput bool
	Sealed   []byte
}

// SecretOutputs returns the dispatch, step name and lower-case name of each secret output
// variable of run, never its value (KTD7).
func SecretOutputs(ctx context.Context, db DB, run int64) ([]SecretRef, error) {
	rows, err := db.Query(ctx, `SELECT dispatch_id, step_name, name FROM run_variables WHERE run_id = $1 AND is_output
		ORDER BY dispatch_id, step_name, name`, run)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SecretRef, error) {
		var s SecretRef
		return s, r.Scan(&s.Dispatch, &s.Step, &s.Name)
	})
}

// SetRunVariables stores vars of a dispatch in one statement behind the job gate, with run_id
// copied from the dispatch. Names are compared without case, so a step that sets Token and then
// TOKEN keeps one row, the last value. ErrNotFound: the gate refused k. A *Refusal with ErrInvalid:
// an empty name, or a name or step name over protocol.MaxNameLength characters; with ErrTooLarge:
// the dispatch would hold more than protocol.MaxVariables variables, and nothing is stored.
func SetRunVariables(ctx context.Context, db DB, k JobKey, vars []RunVariable) error {
	type key struct{ step, name string }
	at := map[key]int{}
	var (
		steps, names []string
		outputs      []bool
		sealed       [][]byte
	)
	for _, v := range vars {
		if v.Name == "" {
			return refuse(ErrInvalid, "a variable has no name")
		}
		if utf8.RuneCountInString(v.Name) > protocol.MaxNameLength || utf8.RuneCountInString(v.StepName) > protocol.MaxNameLength {
			return refuse(ErrInvalid, "variable and step names must be at most %d characters", protocol.MaxNameLength)
		}
		kk := key{noNUL(v.StepName), strings.ToLower(noNUL(v.Name))}
		if i, ok := at[kk]; ok {
			outputs[i], sealed[i] = v.IsOutput, v.Sealed
			continue
		}
		at[kk] = len(names)
		steps, names, outputs, sealed = append(steps, kk.step), append(names, kk.name), append(outputs, v.IsOutput), append(sealed, v.Sealed)
	}
	var found, ok bool
	err := db.QueryRow(ctx, `WITH `+jobGate+`,
		vars AS (SELECT * FROM unnest($4::text[], $5::text[], $6::boolean[], $7::bytea[]) AS v (step_name, name, is_output, sealed)),
		total AS (SELECT count(*) AS n FROM (SELECT step_name, name FROM run_variables WHERE dispatch_id = $1
			UNION SELECT step_name, name FROM vars) u),
		ok AS (SELECT auth.id, auth.run_id FROM auth, total WHERE total.n <= $8),
		ins AS (INSERT INTO run_variables (dispatch_id, run_id, step_name, name, is_output, sealed)
			SELECT ok.id, ok.run_id, vars.* FROM ok, vars
			ON CONFLICT (dispatch_id, step_name, name) DO UPDATE SET is_output = excluded.is_output, sealed = excluded.sealed)
		SELECT EXISTS (SELECT 1 FROM auth), EXISTS (SELECT 1 FROM ok)`,
		k.Dispatch, k.Agent, k.TokenHash, steps, names, outputs, sealed, protocol.MaxVariables).Scan(&found, &ok)
	switch {
	case err != nil:
		return badValue(err)
	case !found:
		return ErrNotFound
	case !ok:
		return refuse(ErrTooLarge, "a dispatch stores at most %d variables", protocol.MaxVariables)
	}
	return nil
}
