package store

import (
	"context"
	"time"
)

// Agent is a worker that executes jobs.
type Agent struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Labels    []string  `json:"labels"`
	TokenHash string    `json:"-"`
	Capacity  int       `json:"capacity"`
	Builtin   bool      `json:"builtin"`
	Disabled  bool      `json:"disabled"`
	Version   string    `json:"version"`
	OS        string    `json:"os"`
	Arch      string    `json:"arch"`
	Executors []string  `json:"executors"`
	LastSeen  NullTime  `json:"last_seen"`
	CreatedAt time.Time `json:"created_at"`
	Online    bool      `json:"online"`
	Running   int       `json:"running"`
}

const agentCols = `id,name,labels,token_hash,capacity,builtin,disabled,version,os,arch,executors,last_seen,created_at`

func scanAgent(r interface{ Scan(...any) error }) (*Agent, error) {
	var a Agent
	var labels, ex string
	if err := r.Scan(&a.ID, &a.Name, &labels, &a.TokenHash, &a.Capacity, &a.Builtin, &a.Disabled, &a.Version, &a.OS, &a.Arch, &ex, &a.LastSeen, &a.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	fromJSON(labels, &a.Labels)
	fromJSON(ex, &a.Executors)
	a.Online = a.LastSeen.Valid && time.Since(a.LastSeen.Time) < 45*time.Second
	return &a, nil
}

// UpsertAgent creates or updates an agent by name.
func (s *Store) UpsertAgent(ctx context.Context, a *Agent) error {
	t := now()
	err := s.DB.QueryRowContext(ctx, `INSERT INTO agents(name,labels,token_hash,capacity,builtin,version,os,arch,executors,last_seen,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET labels=excluded.labels, token_hash=CASE WHEN excluded.token_hash='' THEN agents.token_hash ELSE excluded.token_hash END,
		capacity=excluded.capacity, version=excluded.version, os=excluded.os, arch=excluded.arch, executors=excluded.executors, last_seen=excluded.last_seen
		RETURNING id`,
		a.Name, jsonText(a.Labels), a.TokenHash, a.Capacity, a.Builtin, a.Version, a.OS, a.Arch, jsonText(a.Executors), t, t).Scan(&a.ID)
	return err
}

// AgentByToken resolves an agent token hash.
func (s *Store) AgentByToken(ctx context.Context, hash string) (*Agent, error) {
	return scanAgent(s.DB.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agents WHERE token_hash=? AND token_hash!=''`, hash))
}

// GetAgent fetches an agent.
func (s *Store) GetAgent(ctx context.Context, id int64) (*Agent, error) {
	return scanAgent(s.DB.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agents WHERE id=?`, id))
}

// TouchAgent records a heartbeat.
func (s *Store) TouchAgent(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE agents SET last_seen=? WHERE id=?`, now(), id)
	return err
}

// SetAgentDisabled pauses or resumes an agent.
func (s *Store) SetAgentDisabled(ctx context.Context, id int64, disabled bool) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE agents SET disabled=? WHERE id=?`, disabled, id)
	return err
}

// UpdateAgentConfig changes labels and capacity.
func (s *Store) UpdateAgentConfig(ctx context.Context, id int64, labels []string, capacity int) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE agents SET labels=?, capacity=? WHERE id=?`, jsonText(labels), capacity, id)
	return err
}

// DeleteAgent removes an agent.
func (s *Store) DeleteAgent(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM agents WHERE id=?`, id)
	return err
}

// ListAgents returns agents with their running job counts.
func (s *Store) ListAgents(ctx context.Context) ([]*Agent, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+agentCols+` FROM agents ORDER BY builtin DESC, name`)
	if err != nil {
		return nil, err
	}
	var out []*Agent
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, a)
	}
	rows.Close()
	for _, a := range out {
		a.Running, _ = s.RunningJobsForAgent(ctx, a.ID)
	}
	return out, nil
}

// ---- secrets ----

// Secret metadata (the value is never serialised).
// A secret either holds an encrypted value (Provider == "") or a reference
// to an external secret manager (Provider = vault|aws|gcp, Ref = path).
type Secret struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	PipelineID  int64     `json:"pipeline_id"` // 0 = global
	ValueEnc    string    `json:"-"`
	Provider    string    `json:"provider"`
	Ref         string    `json:"ref"`
	Description string    `json:"description"`
	UpdatedBy   string    `json:"updated_by"`
	UpdatedAt   time.Time `json:"updated_at"`
}

const secretCols = `id,name,pipeline_id,value_enc,provider,ref,description,updated_by,updated_at`

func scanSecret(sc interface{ Scan(...any) error }, x *Secret) error {
	return sc.Scan(&x.ID, &x.Name, &x.PipelineID, &x.ValueEnc, &x.Provider, &x.Ref, &x.Description, &x.UpdatedBy, &x.UpdatedAt)
}

// PutSecret creates or replaces a secret. For a local secret, an empty
// ValueEnc keeps the stored value; an external secret never stores a value.
func (s *Store) PutSecret(ctx context.Context, sec *Secret) error {
	sec.UpdatedAt = now()
	if sec.Provider != "" {
		sec.ValueEnc = ""
	} else {
		sec.Ref = ""
	}
	return s.DB.QueryRowContext(ctx, `INSERT INTO secrets(name,pipeline_id,value_enc,provider,ref,description,updated_by,updated_at) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(name,pipeline_id) DO UPDATE SET
		value_enc=CASE WHEN excluded.provider<>'' THEN '' WHEN excluded.value_enc='' THEN secrets.value_enc ELSE excluded.value_enc END,
		provider=excluded.provider, ref=excluded.ref,
		description=excluded.description, updated_by=excluded.updated_by, updated_at=excluded.updated_at RETURNING id`,
		sec.Name, sec.PipelineID, sec.ValueEnc, sec.Provider, sec.Ref, sec.Description, sec.UpdatedBy, sec.UpdatedAt).Scan(&sec.ID)
}

// DeleteSecret removes a secret.
func (s *Store) DeleteSecret(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM secrets WHERE id=?`, id)
	return err
}

// GetSecret fetches a secret.
func (s *Store) GetSecret(ctx context.Context, id int64) (*Secret, error) {
	var x Secret
	err := scanSecret(s.DB.QueryRowContext(ctx, `SELECT `+secretCols+` FROM secrets WHERE id=?`, id), &x)
	return &x, notFound(err)
}

// FindSecret fetches a secret by name in an exact scope.
func (s *Store) FindSecret(ctx context.Context, name string, pipelineID int64) (*Secret, error) {
	var x Secret
	err := scanSecret(s.DB.QueryRowContext(ctx, `SELECT `+secretCols+` FROM secrets WHERE name=? AND pipeline_id=?`, name, pipelineID), &x)
	return &x, notFound(err)
}

// ListSecrets lists secrets; pipelineID < 0 lists all, otherwise that scope.
func (s *Store) ListSecrets(ctx context.Context, pipelineID int64) ([]*Secret, error) {
	q := `SELECT ` + secretCols + ` FROM secrets`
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
	var out []*Secret
	for rows.Next() {
		var x Secret
		if err := scanSecret(rows, &x); err != nil {
			return nil, err
		}
		out = append(out, &x)
	}
	return out, rows.Err()
}

// SecretsFor returns the secrets visible to a pipeline by name (pipeline scope wins).
func (s *Store) SecretsFor(ctx context.Context, pipelineID int64) (map[string]*Secret, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+secretCols+` FROM secrets WHERE pipeline_id IN (0, ?) ORDER BY pipeline_id`, pipelineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*Secret{}
	for rows.Next() {
		var x Secret
		if err := scanSecret(rows, &x); err != nil {
			return nil, err
		}
		out[x.Name] = &x
	}
	return out, rows.Err()
}

// ---- native plugins ----

// Plugin is a user-defined native step plugin (manifest YAML).
type Plugin struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Manifest    string    `json:"manifest"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// PutPlugin creates or updates a plugin by name.
func (s *Store) PutPlugin(ctx context.Context, p *Plugin) error {
	t := now()
	return s.DB.QueryRowContext(ctx, `INSERT INTO plugins(name,description,manifest,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET description=excluded.description, manifest=excluded.manifest, enabled=excluded.enabled, updated_at=excluded.updated_at
		RETURNING id`, p.Name, p.Description, p.Manifest, p.Enabled, t, t).Scan(&p.ID)
}

// ListPlugins returns all user plugins.
func (s *Store) ListPlugins(ctx context.Context) ([]*Plugin, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,name,description,manifest,enabled,created_at,updated_at FROM plugins ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Plugin
	for rows.Next() {
		var p Plugin
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.Manifest, &p.Enabled, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// DeletePlugin removes a plugin.
func (s *Store) DeletePlugin(ctx context.Context, name string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM plugins WHERE name=?`, name)
	return err
}
