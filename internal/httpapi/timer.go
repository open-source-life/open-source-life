package httpapi

import (
	"net/http"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/model"
)

func (a *API) registerTimers(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/timer", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		sw, err := a.App.TimerState(r.Context(), time.Now())
		write(w, app.TimerResult{WidgetStopwatch: sw, Items: []model.Item{}}, err)
	})
	for _, action := range []string{"start", "stop"} {
		m.HandleFunc("POST /api/v1/timer/"+action, func(w http.ResponseWriter, r *http.Request) {
			if !a.owner(w, r) {
				return
			}
			var cmd app.TimerCommand
			if err := decode(w, r, &cmd); err != nil {
				write(w, nil, err)
				return
			}
			result, err := a.App.ChangeTimer(r.Context(), action == "start", cmd, time.Now())
			write(w, result, err)
		})
	}
}
