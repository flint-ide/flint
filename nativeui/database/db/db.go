// Package db mirrors the types of flint/internal/db that the database area
// uses (docs/design/native-ui.md, rule 3). internal/db can't be imported
// here: it brings the Postgres and ClickHouse drivers into this module,
// whose go.mod doesn't list them. The adapter (gio_database.go) converts;
// field names and JSON tags are internal/db's.
package db

// Driver identifies a supported database engine.
type Driver string

// Drivers.
const (
	Postgres   Driver = "postgres"
	ClickHouse Driver = "clickhouse"
)

// Connection is a saved connection profile (without its password).
type Connection struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Driver      Driver `json:"driver"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Database    string `json:"database"`
	User        string `json:"user"`
	TLS         bool   `json:"tls"`
	TLSInsecure bool   `json:"tlsInsecure"`
	ReadOnly    bool   `json:"readOnly"`
}

// DatabaseInfo is a database on a connection's server.
type DatabaseInfo struct {
	Name       string `json:"name"`
	CanConnect bool   `json:"canConnect"`
	Default    bool   `json:"default"`
}

// Column describes one result or table column.
type Column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Table is a schema entry.
type Table struct {
	Schema  string   `json:"schema"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Columns []Column `json:"columns"`
}

// QueryResult is a (row-limited) result set; Rows hold internal/db's
// normalized values.
type QueryResult struct {
	Columns     []Column `json:"columns"`
	Rows        [][]any  `json:"rows"`
	Truncated   bool     `json:"truncated"`
	Affected    int64    `json:"affected"`
	Command     string   `json:"command"`
	ElapsedMs   int64    `json:"elapsedMs"`
	TableOID    uint32   `json:"tableOid,omitempty"`
	Attnums     []int    `json:"attnums,omitempty"`
	EditBlocked string   `json:"editBlocked,omitempty"`
}

// ExplainBuffers are a plan node's buffer counts.
type ExplainBuffers struct {
	SharedHit     int64 `json:"sharedHit"`
	SharedRead    int64 `json:"sharedRead"`
	SharedDirtied int64 `json:"sharedDirtied"`
	SharedWritten int64 `json:"sharedWritten"`
	LocalHit      int64 `json:"localHit"`
	LocalRead     int64 `json:"localRead"`
	TempRead      int64 `json:"tempRead"`
	TempWritten   int64 `json:"tempWritten"`
}

// PlanDetail is one more property of a plan node.
type PlanDetail struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// PlanNode is a node of a Postgres plan.
type PlanNode struct {
	NodeType            string          `json:"nodeType"`
	Relationship        string          `json:"relationship,omitempty"`
	Relation            string          `json:"relation,omitempty"`
	Alias               string          `json:"alias,omitempty"`
	Index               string          `json:"index,omitempty"`
	JoinType            string          `json:"joinType,omitempty"`
	StartupCost         float64         `json:"startupCost"`
	TotalCost           float64         `json:"totalCost"`
	SelfCost            float64         `json:"selfCost"`
	PlanRows            float64         `json:"planRows"`
	PlanWidth           int64           `json:"planWidth"`
	Analyzed            bool            `json:"analyzed"`
	NeverExecuted       bool            `json:"neverExecuted,omitempty"`
	ActualRows          float64         `json:"actualRows"`
	ActualLoops         float64         `json:"actualLoops"`
	ActualStartupMs     float64         `json:"actualStartupMs"`
	ActualTotalMs       float64         `json:"actualTotalMs"`
	TotalMs             float64         `json:"totalMs"`
	SelfMs              float64         `json:"selfMs"`
	Filter              string          `json:"filter,omitempty"`
	RowsRemovedByFilter float64         `json:"rowsRemovedByFilter,omitempty"`
	Buffers             *ExplainBuffers `json:"buffers,omitempty"`
	Details             []PlanDetail    `json:"details"`
	Warnings            []string        `json:"warnings"`
	Children            []PlanNode      `json:"children"`
}

// ExplainLine is a line of a text plan (ClickHouse).
type ExplainLine struct {
	Depth int    `json:"depth"`
	Text  string `json:"text"`
}

// ExplainResult is a statement's plan.
type ExplainResult struct {
	Driver        Driver        `json:"driver"`
	Analyze       bool          `json:"analyze"`
	Statement     string        `json:"statement"`
	Raw           string        `json:"raw"`
	Plan          *PlanNode     `json:"plan,omitempty"`
	PlanningMs    float64       `json:"planningMs"`
	ExecutionMs   float64       `json:"executionMs"`
	Warnings      int           `json:"warnings"`
	RolledBack    bool          `json:"rolledBack"`
	Lines         []ExplainLine `json:"lines,omitempty"`
	NeedsConfirm  bool          `json:"needsConfirm"`
	ConfirmReason string        `json:"confirmReason,omitempty"`
	ElapsedMs     int64         `json:"elapsedMs"`
}

// HistoryEntry is one executed statement of a connection.
type HistoryEntry struct {
	ID         int64  `json:"id"`
	Database   string `json:"database"`
	SQL        string `json:"sql"`
	At         int64  `json:"at"`
	DurationMs int64  `json:"durationMs"`
	Rows       int64  `json:"rows"`
	Error      string `json:"error,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

// HistoryFilter selects history entries.
type HistoryFilter struct {
	Database     string `json:"database"`
	AllDatabases bool   `json:"allDatabases"`
	Filter       string `json:"filter"`
	Limit        int    `json:"limit"`
}

// Value kinds of editable columns.
const (
	KindText   = "text"
	KindNumber = "number"
	KindBool   = "bool"
	KindJSON   = "json"
)

// EditColumn is one column of an editable table.
type EditColumn struct {
	Attnum         int    `json:"attnum"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	Kind           string `json:"kind"`
	NotNull        bool   `json:"notNull"`
	HasDefault     bool   `json:"hasDefault"`
	PrimaryKey     bool   `json:"primaryKey"`
	Editable       bool   `json:"editable"`
	ReadOnlyReason string `json:"readOnlyReason,omitempty"`
}

// EditTarget is a table whose rows can be edited by primary key.
type EditTarget struct {
	TableOID uint32       `json:"tableOid"`
	Schema   string       `json:"schema"`
	Table    string       `json:"table"`
	Key      []string     `json:"key"`
	Columns  []EditColumn `json:"columns"`
}

// Edit operations.
const (
	EditUpdate = "update"
	EditInsert = "insert"
	EditDelete = "delete"
)

// RowEdit is one staged change; values are strings or nil (NULL).
type RowEdit struct {
	Op     string         `json:"op"`
	Key    map[string]any `json:"key"`
	Values map[string]any `json:"values"`
}

// EditBatch is a set of changes to one table.
type EditBatch struct {
	TableOID uint32    `json:"tableOid"`
	Edits    []RowEdit `json:"edits"`
}

// EditResult is what applying a batch did.
type EditResult struct {
	Statements int    `json:"statements"`
	Affected   int64  `json:"affected"`
	SQL        string `json:"sql"`
	ElapsedMs  int64  `json:"elapsedMs"`
}
