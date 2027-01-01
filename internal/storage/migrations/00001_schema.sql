-- +goose Up
CREATE TABLE meta(
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE definitions(
	stream_id TEXT NOT NULL,
	revision TEXT NOT NULL,
	json TEXT NOT NULL,
	PRIMARY KEY(stream_id, revision)
);
CREATE TABLE definition_heads(
	stream_id TEXT PRIMARY KEY,
	revision TEXT NOT NULL,
	hlc TEXT NOT NULL DEFAULT '',
	FOREIGN KEY(stream_id, revision) REFERENCES definitions(stream_id, revision)
);

CREATE TABLE items(
	id TEXT PRIMARY KEY,
	stream_id TEXT NOT NULL,
	revision TEXT NOT NULL,
	hlc TEXT NOT NULL DEFAULT '',
	json TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	deleted INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX items_collection_order ON items(stream_id, deleted, updated_at DESC, json_extract(json, '$.fields.title') COLLATE NOCASE, id);
CREATE INDEX items_time_entries_end ON items(json_extract(json, '$.fields.end_time'))
 WHERE deleted = 0 AND stream_id = 'time_entries';
CREATE INDEX items_time_entries_running ON items(id)
 WHERE deleted = 0 AND stream_id = 'time_entries' AND coalesce(json_extract(json,'$.fields.end_time'),'')='';
CREATE INDEX items_time_entries_start ON items(stream_id, deleted, json_extract(json, '$.fields.start_time') DESC, id)
	WHERE deleted = 0 AND stream_id = 'time_entries';

CREATE TABLE revisions(
	item_id TEXT NOT NULL,
	revision TEXT NOT NULL,
	json TEXT NOT NULL,
	PRIMARY KEY(item_id, revision)
);

CREATE TABLE events(
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	id TEXT NOT NULL UNIQUE,
	item_id TEXT NOT NULL,
	revision TEXT NOT NULL,
	event_time TEXT,
	kind TEXT NOT NULL,
	json TEXT NOT NULL
);
CREATE INDEX events_time ON events(event_time, id);
CREATE INDEX events_read_generation ON events(seq) WHERE kind != 'source.changed';
CREATE INDEX events_item_history ON events(item_id, seq)
	WHERE kind NOT IN ('preferences.update', 'source.changed');
CREATE INDEX events_timeline_time ON events(event_time, id)
	WHERE kind NOT IN ('record.import', 'preferences.update', 'source.changed')
	AND coalesce(json_extract(json, '$.stream_id'), '') != '';

CREATE TABLE operations(
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	id TEXT NOT NULL UNIQUE,
	hash TEXT NOT NULL,
	json TEXT NOT NULL,
	result TEXT NOT NULL,
	state TEXT NOT NULL
);

CREATE VIRTUAL TABLE search USING fts5(id UNINDEXED, stream_id UNINDEXED, text, tokenize='unicode61');

CREATE TABLE preferences(
	key TEXT PRIMARY KEY,
	hlc TEXT NOT NULL DEFAULT '',
	json TEXT NOT NULL
);

CREATE TABLE exports(
	id TEXT PRIMARY KEY,
	state TEXT NOT NULL,
	json TEXT NOT NULL,
	private_path TEXT
);

CREATE TABLE processing_jobs(
	id TEXT PRIMARY KEY,
	label TEXT NOT NULL,
	kind TEXT NOT NULL,
	state TEXT NOT NULL DEFAULT 'queued',
	checkpoint TEXT NOT NULL DEFAULT '{}',
	due INTEGER NOT NULL DEFAULT 0,
	attempts INTEGER NOT NULL DEFAULT 0,
	last_attempt TEXT NOT NULL DEFAULT '',
	last_success TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT '',
	progress INTEGER NOT NULL DEFAULT 0,
	paused INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE processing_results(
	id TEXT PRIMARY KEY,
	processor TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	json TEXT NOT NULL
);
CREATE INDEX processing_results_processor ON processing_results(processor);

CREATE TABLE collector_sources(
	id TEXT PRIMARY KEY,
	config TEXT NOT NULL,
	checked_at TEXT NOT NULL DEFAULT '',
	changed_at TEXT NOT NULL DEFAULT '',
	received_at TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT 'Awaiting first completed source check'
);

CREATE TABLE mesh_ops(
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	id TEXT NOT NULL UNIQUE,
	author TEXT NOT NULL DEFAULT '',
	prev TEXT NOT NULL DEFAULT '',
	hlc TEXT NOT NULL,
	node_id TEXT NOT NULL,
	kind TEXT NOT NULL,
	entity_id TEXT NOT NULL,
	payload TEXT NOT NULL,
	sig TEXT NOT NULL,
	received_at TEXT NOT NULL,
 pending INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX mesh_pending ON mesh_ops(seq) WHERE pending=1;
CREATE INDEX mesh_ops_hlc ON mesh_ops(hlc, id, kind);
CREATE INDEX mesh_ops_prev ON mesh_ops(prev) WHERE prev != '';
CREATE INDEX mesh_ops_identity_seq ON mesh_ops(seq) WHERE kind = 'identity';
CREATE INDEX mesh_ops_live ON mesh_ops(seq) WHERE kind != 'archive.put';

CREATE TABLE mesh_witnesses(
	root TEXT NOT NULL,
	tree_size INTEGER NOT NULL,
	witness_author TEXT NOT NULL,
	witness_pub TEXT NOT NULL,
	timestamp TEXT NOT NULL,
	sig TEXT NOT NULL,
	PRIMARY KEY(root, witness_author)
);

CREATE TABLE mesh_peers(
	id TEXT PRIMARY KEY,
	url TEXT NOT NULL UNIQUE,
	name TEXT NOT NULL DEFAULT '',
	remote_node_id TEXT NOT NULL DEFAULT '',
	remote_author_id TEXT NOT NULL DEFAULT '',
	remote_pub_key TEXT NOT NULL DEFAULT '',
	verified_tree_size INTEGER NOT NULL DEFAULT 0,
	verified_root TEXT NOT NULL DEFAULT '',
	last_seq INTEGER NOT NULL DEFAULT 0,
	pushed_seq INTEGER NOT NULL DEFAULT 0,
	last_seen TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'idle',
	last_error TEXT NOT NULL DEFAULT ''
);

CREATE TABLE archive_published(
	key TEXT PRIMARY KEY,
	fingerprint TEXT NOT NULL,
	index_fp TEXT NOT NULL DEFAULT ''
);

CREATE TABLE collector_files(
	path TEXT PRIMARY KEY,
	sha256 TEXT NOT NULL,
	hlc TEXT NOT NULL DEFAULT '',
	deleted INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE collector_secrets(
	collector_id TEXT PRIMARY KEY,
	hlc TEXT NOT NULL DEFAULT '',
	ciphertext TEXT NOT NULL,
	updated_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE wiki_files(
	path TEXT PRIMARY KEY,
	sha256 TEXT NOT NULL DEFAULT '',
	size INTEGER NOT NULL DEFAULT 0,
	mime TEXT NOT NULL DEFAULT 'application/octet-stream',
	mtime TEXT NOT NULL DEFAULT '',
	hlc TEXT NOT NULL DEFAULT '',
	deleted INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE wiki_history(
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	path TEXT NOT NULL,
	sha256 TEXT NOT NULL DEFAULT '',
	size INTEGER NOT NULL DEFAULT 0,
	mime TEXT NOT NULL DEFAULT 'application/octet-stream',
	recorded_at TEXT NOT NULL,
	hlc TEXT NOT NULL DEFAULT '',
	deleted INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX wiki_history_time ON wiki_history(recorded_at, seq);
CREATE INDEX wiki_history_path ON wiki_history(path, recorded_at DESC, seq DESC);

CREATE VIRTUAL TABLE wiki_search USING fts5(
	path UNINDEXED,
	title,
	aliases,
	tags,
	doc_type,
	body,
 status UNINDEXED,
 tag_json UNINDEXED,
	tokenize='porter unicode61'
);

CREATE TABLE embeddings(
	doc_key TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	doc_id TEXT NOT NULL,
	stream_id TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL,
	dims INTEGER NOT NULL,
	content_hash TEXT NOT NULL,
	vector BLOB NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX embeddings_kind_model ON embeddings(kind, model);

CREATE TABLE device_pings(
	id TEXT PRIMARY KEY,
	hlc TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'ringing',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	expires_at TEXT NOT NULL DEFAULT '',
	json TEXT NOT NULL
);
CREATE INDEX device_pings_updated ON device_pings(updated_at DESC, id);

-- +goose Down
DROP TABLE device_pings;
DROP TABLE embeddings;
DROP TABLE wiki_search;
DROP TABLE wiki_history;
DROP TABLE wiki_files;
DROP TABLE collector_secrets;
DROP TABLE collector_files;
DROP TABLE archive_published;
DROP TABLE mesh_witnesses;
DROP TABLE mesh_peers;
DROP TABLE mesh_ops;
DROP TABLE collector_sources;
DROP TABLE processing_results;
DROP TABLE processing_jobs;
DROP TABLE exports;
DROP TABLE preferences;
DROP TABLE search;
DROP TABLE operations;
DROP TABLE events;
DROP TABLE revisions;
DROP TABLE items;
DROP TABLE definition_heads;
DROP TABLE definitions;
DROP TABLE meta;
