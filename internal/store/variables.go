package store

import (
	"context"
	"time"
)

// Variable is a plain-text configuration value. Unlike a secret it is stored
// and returned as-is and is not masked in logs. PipelineID 0 = global; a
// pipeline-scoped variable overrides a global one with the same name.
type Variable struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	PipelineID  int64     `json:"pipeline_id"`
	Value       string    `json:"value"`
	Description string    `json:"description"`
	UpdatedBy   string    `json:"updated_by"`
	UpdatedAt   time.Time `json:"updated_at"`
}

const variableCols = `id,name,pipeline_id,value,description,updated_by,updated_at`

func scanVariable(sc interface{ Scan(...any) error }, x *Variable) error {
	return sc.Scan(&x.ID, &x.Name, &x.PipelineID, &x.Value, &x.Description, &x.UpdatedBy, &x.UpdatedAt)
}

// PutVariable creates or replaces a variable (keyed by name and scope).
func (s *Store) PutVariable(ctx context.Context, v *Variable) error {
	v.UpdatedAt = now()
	return s.DB.QueryRowContext(ctx, `INSERT INTO variables(name,pipeline_id,value,description,updated_by,updated_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(name,pipeline_id) DO UPDATE SET value=excluded.value, description=excluded.description,
		updated_by=excluded.updated_by, updated_at=excluded.updated_at RETURNING id`,
		v.Name, v.PipelineID, v.Value, v.Description, v.UpdatedBy, v.UpdatedAt).Scan(&v.ID)
}

// DeleteVariable removes a variable.
func (s *Store) DeleteVariable(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM variables WHERE id=?`, id)
	return err
}

// GetVariable fetches a variable by id.
func (s *Store) GetVariable(ctx context.Context, id int64) (*Variable, error) {
	var x Variable
	err := scanVariable(s.DB.QueryRowContext(ctx, `SELECT `+variableCols+` FROM variables WHERE id=?`, id), &x)
	return &x, notFound(err)
}

// ListVariables lists variables; pipelineID < 0 lists all, otherwise that scope.
func (s *Store) ListVariables(ctx context.Context, pipelineID int64) ([]*Variable, error) {
	q := `SELECT ` + variableCols + ` FROM variables`
	var args []any
	if pipelineID >= 0 {
		q += ` WHERE pipeline_id=?`
		args = append(args, pipelineID)
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY pipeline_id, name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Variable
	for rows.Next() {
		var x Variable
		if err := scanVariable(rows, &x); err != nil {
			return nil, err
		}
		out = append(out, &x)
	}
	return out, rows.Err()
}

// VariablesFor returns the variable values visible to a pipeline by name
// (pipeline scope wins over global). pipelineID 0 returns only globals.
func (s *Store) VariablesFor(ctx context.Context, pipelineID int64) (map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT name,value FROM variables WHERE pipeline_id IN (0, ?) ORDER BY pipeline_id`, pipelineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}
