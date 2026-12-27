// Package model defines the shared storage and HTTP vocabulary. IDs and timestamps
// are strings intentionally: source integers must not lose JavaScript precision.
package model

import "encoding/json"

type Object = map[string]any

type Field struct {
	Path                string   `json:"path"`
	Label               string   `json:"label"`
	Type                string   `json:"type"`
	Description         string   `json:"description,omitempty"`
	Unit                string   `json:"unit,omitempty"`
	Missingness         string   `json:"missingness,omitempty"`
	TimeRole            string   `json:"time_role,omitempty"`
	Editable            bool     `json:"editable"`
	Required            bool     `json:"required,omitempty"`
	Indexed             bool     `json:"indexed,omitempty"`
	Enum                []string `json:"enum,omitempty"`
}

type Behavior struct {
	Kind        string              `json:"kind"`
	Version     int                 `json:"version"`
	Field       string              `json:"field,omitempty"`
	Values      []string            `json:"values,omitempty"`
	Transitions map[string][]string `json:"transitions,omitempty"`
}

type Display struct {
	Renderer       string `json:"renderer"`
	TitleField     string `json:"title_field,omitempty"`
	BodyField      string `json:"body_field,omitempty"`
	ValueField     string `json:"value_field,omitempty"`
	LatitudeField  string `json:"latitude_field,omitempty"`
	LongitudeField string `json:"longitude_field,omitempty"`
	Color          string `json:"color,omitempty"`
}

type Definition struct {
	Revision          string             `json:"revision,omitempty"`
	Category          string             `json:"category,omitempty"`
	Color             string             `json:"color,omitempty"`
	Unit              string             `json:"unit,omitempty"`
	ID                string             `json:"id"`
	DefinitionVersion int                `json:"definition_version"`
	Label             string             `json:"label"`
	SchemaRef         string             `json:"schema_ref"`
	Origin            string             `json:"origin"`
	Description       string             `json:"description,omitempty"`
	Fields            []Field            `json:"fields"`
	Filters           []string           `json:"filters"`
	Capabilities      []string           `json:"capabilities"`
	Behaviors         []Behavior         `json:"behaviors"`
	Display           Display            `json:"display"`
	Calculations      []Calculation      `json:"calculations,omitempty"`
	Metrics           []MetricDefinition `json:"metrics,omitempty"`
}

// MetricDefinition describes a discovered measurement, independently of a viewport.
type MetricDefinition struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Unit      string `json:"unit"`
	Group     string `json:"group"`
	Aggregate string `json:"aggregate"`
}

type Calculation struct {
	ID          string `json:"id"`
	Version     int    `json:"version"`
	Field       string `json:"field,omitempty"`
	Unit        string `json:"unit,omitempty"`
	Missingness string `json:"missingness,omitempty"`
}

type Registry struct {
	RegistryVersion string       `json:"registry_version"`
	Streams         []Definition `json:"streams"`
}

type Item struct {
	DefinitionRevision string          `json:"definition_revision,omitempty"`
	ID                 string          `json:"id"`
	StreamID           string          `json:"stream_id"`
	DefinitionVersion  int             `json:"definition_version"`
	Revision           string          `json:"revision"`
	Fields             Object   `json:"fields"`
	Body               string   `json:"body"`
	CreatedAt          string   `json:"created_at,omitempty"`
	UpdatedAt          string   `json:"updated_at,omitempty"`
	Deleted            bool     `json:"deleted"`
	SyncStatus         string   `json:"sync_status"`
	SourceOwned        bool     `json:"source_owned"`
	Protected          bool     `json:"protected"`
}

type Record struct {
	DefinitionRevision string  `json:"definition_revision,omitempty"`
	ID                 string  `json:"id"`
	StreamID           string  `json:"stream_id"`
	DefinitionVersion  int     `json:"definition_version"`
	SchemaVersion      int     `json:"schema_version"`
	Origin             string  `json:"origin"`
	EventTime          *string `json:"event_time"`
	EndTime            *string `json:"end_time"`
	CollectedAt        *string `json:"collected_at"`
	Revision           string  `json:"revision"`
	Payload            Object  `json:"payload"`
	Provenance         Object  `json:"provenance"`
	Media              []Media `json:"media"`
	ItemID             string  `json:"item_id,omitempty"`
	SourceRef          string  `json:"source_ref,omitempty"`
	Deleted            bool    `json:"deleted,omitempty"`
}

type Media struct {
	ID           string `json:"id"`
	MIME         string `json:"mime"`
	Name         string `json:"name,omitempty"`
	Size         string `json:"size,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
	URL          string `json:"url,omitempty"`
	Local  bool   `json:"local"`
	Remote bool   `json:"remote"`
}

type Operation struct {
	ID            string   `json:"id"`
	DeviceID      string   `json:"device_id"`
	Kind          string   `json:"kind"`
	ItemID        string   `json:"item_id"`
	BaseRevision  string   `json:"base_revision"`
	SchemaVersion int      `json:"schema_version"`
	EditedAt      string   `json:"edited_at"`
	Dependencies  []string `json:"dependencies"`
	Payload       Object   `json:"payload"`
}

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details Object `json:"details,omitempty"`
}

func (e *Error) Error() string { return e.Message }

type OperationResult struct {
	OperationID string      `json:"operation_id"`
	Status      string      `json:"status"`
	Revision    string      `json:"revision,omitempty"`
	Item        *Item       `json:"item,omitempty"`
	Definition  *Definition `json:"definition,omitempty"`
	Error       *Error      `json:"error,omitempty"`
	AcceptedAt  string      `json:"accepted_at,omitempty"`
}

type Event struct {
	OriginalTime string          `json:"original_time,omitempty"`
	ID           string          `json:"id"`
	Sequence     int64           `json:"sequence,string"`
	ItemID       string          `json:"item_id"`
	StreamID     string          `json:"stream_id"`
	Revision     string          `json:"revision"`
	Kind         string          `json:"kind"`
	EventTime    string          `json:"event_time"`
	AcceptedAt   *string         `json:"accepted_at"`
	OperationID  string          `json:"operation_id"`
	Snapshot     json.RawMessage `json:"snapshot,omitempty"`
}

type List[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
	Generation string  `json:"generation,omitempty"`
}

type Coverage struct {
	SourceID    string   `json:"source_id"`
	Checkpoint  string   `json:"checkpoint"`
	Records     string   `json:"records"`
	Complete    bool     `json:"complete"`
	Missing     []string `json:"missing"`
	CollectedAt *string  `json:"collected_at"`
	SyncedAt    *string  `json:"synced_at"`
}

type SyncStatus struct {
	State          string  `json:"state"`
	NodeID         string  `json:"node_id,omitempty"`
	Peers          int     `json:"peers"`
	ConnectedPeers int     `json:"connected_peers"`
	OpCount        int64   `json:"op_count"`
	LastSyncedAt   *string `json:"last_synced_at"`
}

type TimelineBounds struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type Bootstrap struct {
	Mode            string          `json:"mode"`
	Owner           bool            `json:"owner"`
	Public          bool            `json:"public"`
	DeviceID        string          `json:"device_id"`
	RegistryVersion string          `json:"registry_version"`
	EventCursor     string          `json:"event_cursor"`
	Capabilities    Object          `json:"capabilities"`
	Preferences     Object          `json:"preferences"`
	Coverage        []Coverage      `json:"coverage"`
	Sync            SyncStatus      `json:"sync"`
	TimelineBounds  *TimelineBounds `json:"timeline_bounds,omitempty"`
	CSRFToken       string          `json:"csrf_token,omitempty"`
	Version         string          `json:"version"`
}

type Vault struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	Active    bool   `json:"active"`
	Default   bool   `json:"default,omitempty"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

type VaultsState struct {
	ActiveID string  `json:"active_id"`
	Vaults   []Vault `json:"vaults"`
}
