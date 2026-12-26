package main

import (
	"errors"
	"log"
	"log/slog"
	"os"

	"whatsapp-mcp/src/commands"
)

// The answer to a command line that names no command
var errorUsage = errors.New("usage: whatsapp-mcp server | worker | migrate | wait-for-migration | status | purge <email>")

// Runs one command of the image
func main() {
	// Each log line goes to the standard output, where the container runtime reads it
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))
	failure := run(os.Args[1:])

	if failure != nil {
		log.Fatal(failure)
	}
}

// Runs the command that the arguments name
func run(arguments []string) error {
	// Only purge takes an argument, the email of the person
	if len(arguments) == 2 && arguments[0] == "purge" {
		return commands.Purge(arguments[1])
	}

	// Every other command has no argument
	if len(arguments) != 1 {
		return errorUsage
	}

	// Each process of the image has its command
	switch arguments[0] {
	case "server":
		return commands.Serve()
	case "worker":
		return commands.Work()
	case "migrate":
		return commands.Migrate()
	case "wait-for-migration":
		return commands.WaitForMigration()
	case "status":
		return commands.PrintStatus()
	}

	// No command has this name
	return errorUsage
}
