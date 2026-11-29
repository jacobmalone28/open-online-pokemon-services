package handlers

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/middleware"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/trade"
)

type LinkRequest struct {
	With int `json:"with"`
}

// this must upgrade the connection to a websocket and then handle messages related to trading pokemon between trainers. The exact message format and trade logic is up to you, but it should allow trainers to propose trades, accept or reject trades, and complete trades when both parties agree.
func NewLinkHandler(t *trade.LinkTradeService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {

		trainerID, ok := middleware.GetTrainerIDFromContext(r.Context())
		if !ok {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		var req LinkRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		if err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		if req.With == 0 {
			http.Error(w, "with is required", http.StatusBadRequest)
			return
		}

		t.CreateTradeRequest(trainerID, req.With)

		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			http.Error(w, "Failed to upgrade to websocket", http.StatusInternalServerError)
			return
		}

		// move websocket connection handling to a separate goroutine so we can handle multiple connections concurrently
		go func() {
			defer c.CloseNow()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			for {
				// read message from websocket
				var message any
				err := wsjson.Read(ctx, c, &message)
				if err != nil {
					return
				}
				// process the message
			}
		}()
	}
}