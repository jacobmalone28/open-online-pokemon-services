package handlers

import (
	"net/http"
)

func NewWhoAmIHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("You are authenticated!"))
	}
}