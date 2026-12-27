package ingest

// Current entity snapshots and identified occurrences share one representative
// across pages, placeholders, and overview. A key tie-break makes equal-time
// imports deterministic. Independent polling observations and history stay intact.
const newerProjection = `newer.entity=i.entity AND newer.kind!='observation' AND (newer.observed>i.observed OR (newer.observed IS i.observed AND newer.key<i.key))`
const mirrorTarget = `json_extract(i.data,'$.mirrorOf')`
const hasMirror = mirrorTarget + ` IS NOT NULL AND ` + mirrorTarget + ` IS NOT i.entity`
const currentRecordProjection = `(i.entity IS NULL OR i.kind='observation' OR NOT EXISTS(SELECT 1 FROM timeline_index newer JOIN records live ON live.key=newer.key WHERE ` + newerProjection + `))
 AND NOT (` + hasMirror + ` AND EXISTS(SELECT 1 FROM timeline_index original JOIN records live ON live.key=original.key WHERE original.entity=` + mirrorTarget + ` AND original.kind!='observation'))`
const currentProjection = `(i.entity IS NULL OR i.kind='observation' OR NOT EXISTS(SELECT 1 FROM overview_projection newer WHERE ` + newerProjection + `))
 AND NOT (` + hasMirror + ` AND EXISTS(SELECT 1 FROM overview_projection original WHERE original.entity=` + mirrorTarget + ` AND original.kind!='observation'))`
