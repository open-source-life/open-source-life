// Build DOM test fixtures through the same parser and projections as the live node.
package main

import (
	"encoding/json"
	"github.com/open-source-life/open-source-life/internal/journal"
	"os"
	"time"
)

func main() {
	var in struct {
		Data    journal.Data
		Now     time.Time
		Metrics []journal.Metric
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		panic(err)
	}
	enc := json.NewEncoder(os.Stdout)
	if in.Metrics != nil {
		if err := enc.Encode(journal.Preview(in.Data, in.Metrics)); err != nil {
			panic(err)
		}
		return
	}
	j, err := journal.Parse(in.Data, in.Now)
	if err != nil && len(in.Data.Weeks) > 0 {
		panic(err)
	}
	if err := enc.Encode(journal.BuildView(in.Data, j, in.Now)); err != nil {
		panic(err)
	}
}
