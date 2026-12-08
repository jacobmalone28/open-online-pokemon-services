package app

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/identity/auth"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/identity/profile"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/social/friend"
)

// features lists every feature's registration function. A new feature is
// enabled by adding its Register here.
var features = []func(*platform.Services){
	auth.Register,
	profile.Register,
	friend.Register,
}

func newServices(pool *pgxpool.Pool) *platform.Services {
	services := &platform.Services{
		DB:       pool,
		Routes:   http.NewServeMux(),
		Realtime: realtime.New(auth.SessionValidator(pool)),
	}
	services.Routes.Handle("GET /api/v1/ws", services.Realtime)
	for _, register := range features {
		register(services)
	}
	return services
}
