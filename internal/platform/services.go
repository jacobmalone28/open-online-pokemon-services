// Package platform holds the infrastructure shared by every feature.
package platform

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/cleanup"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime"
)

// Services is what a feature receives when it registers. A feature adds its
// REST routes to Routes, its WebSocket message types and presence listeners to
// Realtime, and its expired-record jobs to Cleanup.
type Services struct {
	DB       *pgxpool.Pool
	Routes   *http.ServeMux
	Realtime *realtime.Hub
	Cleanup  []cleanup.Job
}
