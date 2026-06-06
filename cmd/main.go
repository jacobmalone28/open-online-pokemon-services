package main

import (
	"fmt"
	"net/http"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/auth"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/config"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/database"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/handlers"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/middleware"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/trainer"

	_ "github.com/joho/godotenv/autoload"
)

func main() {

	cfg := config.LoadConfig()
	err := cfg.Validate()
	if err != nil {
		panic(fmt.Errorf("invalid config: %w", err))
	}

	var appName string = cfg.App.Name
	var appVersion string = cfg.App.Version
	var appDebug bool = cfg.App.Debug

	fmt.Printf("%s v.%s", appName, appVersion)
	if appDebug {
		fmt.Println(" (debug mode)")
	} else {
		fmt.Println()
	}

	fmt.Printf("Connecting to database at %s:%d...\n", cfg.Database.Host, cfg.Database.Port)

	db, err := database.Connect(cfg.Database)
	if err != nil {
		panic(err)
	}
	defer db.Close()

	authService := auth.NewAuthService(cfg.Auth, db)

	trainerService := trainer.NewTrainerService(cfg.Trainer, db)

	http.HandleFunc("/challenge", handlers.NewChallengeHandler(authService))
	http.HandleFunc("/register", handlers.NewRegisterHandler(authService, trainerService))
	http.HandleFunc("/login", handlers.NewLoginHandler(authService, trainerService))
	http.HandleFunc("/whoami", middleware.AuthorizationMiddleware(authService)(handlers.NewWhoAmIHandler()))

	http.ListenAndServe(fmt.Sprintf(":%d", cfg.App.Port), nil)
}
