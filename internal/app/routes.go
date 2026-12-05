package app

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/handler"
)

func routes(pool *pgxpool.Pool, webSocket *handler.WebSocketHandler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/auth/challenge", handler.ChallengeHandler(pool))
	mux.Handle("POST /api/v1/auth/complete", handler.CompleteHandler(pool))
	mux.Handle("GET /api/v1/profile", handler.ProfileHandler(pool))
	mux.Handle("POST /api/v1/profile", handler.ProfileHandler(pool))
	mux.Handle("GET /api/v1/friends", handler.FriendHandler(pool, webSocket))
	mux.Handle("DELETE /api/v1/friends/{account_id}", handler.FriendHandler(pool, webSocket))
	mux.Handle("GET /api/v1/friends/requests", handler.FriendRequestHandler(pool, webSocket))
	mux.Handle("POST /api/v1/friends/requests", handler.FriendRequestHandler(pool, webSocket))
	mux.Handle("POST /api/v1/friends/requests/{account_id}/accept", handler.FriendRequestHandler(pool, webSocket))
	mux.Handle("DELETE /api/v1/friends/requests/{account_id}", handler.FriendRequestHandler(pool, webSocket))
	mux.Handle("GET /api/v1/ws", webSocket)

	return mux
}
