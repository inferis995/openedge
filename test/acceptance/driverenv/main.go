// Command driverenv prints what driver-manager gives the driver of a gateway
// and nobody else: the drivers' own database login, which it makes, and the
// key of the gateway's secrets. The acceptance run starts the drivers itself.
//
//	DB_HOST=… DB_USER=… DB_PASSWORD=… DB_NAME=… ENCRYPTION_KEY=… driverenv 3
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

func main() {
	log.SetOutput(os.Stderr)
	id, err := strconv.Atoi(os.Args[len(os.Args)-1])
	if err != nil {
		log.Fatal("driverenv GATEWAY")
	}
	cfg := db.Config{Host: os.Getenv("DB_HOST"), Port: 5432, User: os.Getenv("DB_USER"), Password: os.Getenv("DB_PASSWORD"),
		Database: os.Getenv("DB_NAME"), SkipMigrations: true}
	conn, err := db.Connect(cfg)
	if err != nil {
		log.Fatal(err)
	}
	user, password, err := db.DriverLogin(context.Background(), conn, cfg)
	if err != nil {
		log.Fatal(err)
	}
	_, _ = fmt.Fprintf(os.Stdout, "DB_USER=%s\nDB_PASSWORD=%s\nGATEWAY_KEY=%s\n", user, password, crypto.GatewayKey(id))
}
