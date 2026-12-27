package ingest

// Immutable catalogs allow background publication without racing media requests.
type mediaCatalog struct {
	IDs    map[string]MediaSnapshot
	Loaded bool
}

var emptyMediaCatalog = mediaCatalog{}

func (a *Archive) mediaCatalog() *mediaCatalog {
	if c := a.catalog.Load(); c != nil {
		return c
	}
	return &emptyMediaCatalog
}
