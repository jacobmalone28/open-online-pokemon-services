package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/config"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/database"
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

	db, err := database.Init(cfg.Database)
	if err != nil {
		panic(err)
	}
	defer db.Close()

	trainerService := trainer.NewTrainerService(cfg.Trainer, db)
	trainerService.StartNonceCleanup(context.Background(), time.Minute, 10*time.Minute)

	http.HandleFunc("/challenge", trainer.NewChallengeHandler(trainerService))

	http.ListenAndServe(fmt.Sprintf(":%d", cfg.App.Port), nil)
}
