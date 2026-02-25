// Program migrate creates the Spanner instance and database (if needed) and
// applies DDL from migrations/001_initial_schema.sql. Use for local development
// with the emulator after docker-compose up -d. Reads SPANNER_PROJECT,
// SPANNER_INSTANCE, SPANNER_DATABASE; SPANNER_EMULATOR_HOST must be set for
// the emulator.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	database "cloud.google.com/go/spanner/admin/database/apiv1"
	databasepb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	instance "cloud.google.com/go/spanner/admin/instance/apiv1"
	instancepb "cloud.google.com/go/spanner/admin/instance/apiv1/instancepb"
)

func main() {
	project := envOrDefault("SPANNER_PROJECT", "test-project")
	instanceID := envOrDefault("SPANNER_INSTANCE", "test-instance")
	databaseID := envOrDefault("SPANNER_DATABASE", "test-database")
	migrationPath := envOrDefault("MIGRATION_FILE", "migrations/001_initial_schema.sql")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	ddl, err := os.ReadFile(migrationPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read migration file %s: %v\n", migrationPath, err)
		os.Exit(1)
	}
	statements := splitDDL(string(ddl))
	if len(statements) == 0 {
		fmt.Fprintf(os.Stderr, "no DDL statements in %s\n", migrationPath)
		os.Exit(1)
	}

	instAdmin, err := instance.NewInstanceAdminClient(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "instance admin client: %v\n", err)
		os.Exit(1)
	}
	defer instAdmin.Close()

	instPath := fmt.Sprintf("projects/%s/instances/%s", project, instanceID)
	op, err := instAdmin.CreateInstance(ctx, &instancepb.CreateInstanceRequest{
		Parent:     "projects/" + project,
		InstanceId: instanceID,
		Instance: &instancepb.Instance{
			Config:      fmt.Sprintf("projects/%s/instanceConfigs/emulator-config", project),
			DisplayName: "Emulator",
			NodeCount:   1,
		},
	})
	if err == nil {
		if _, err := op.Wait(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "wait instance: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Created instance:", instPath)
	} else {
		if !isAlreadyExists(err) {
			fmt.Fprintf(os.Stderr, "create instance: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Instance already exists:", instPath)
	}

	dbAdmin, err := database.NewDatabaseAdminClient(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database admin client: %v\n", err)
		os.Exit(1)
	}
	defer dbAdmin.Close()

	dbOp, err := dbAdmin.CreateDatabase(ctx, &databasepb.CreateDatabaseRequest{
		Parent:          instPath,
		CreateStatement: fmt.Sprintf("CREATE DATABASE `%s`", databaseID),
		ExtraStatements: statements,
	})
	if err != nil {
		if isAlreadyExists(err) {
			fmt.Println("Database already exists; schema may already be applied.")
			fmt.Println("To recreate, drop the database first (e.g. via gcloud spanner databases delete).")
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "create database: %v\n", err)
		os.Exit(1)
	}
	if _, err := dbOp.Wait(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "wait database: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Created database and applied schema:", instPath+"/databases/"+databaseID)
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func splitDDL(raw string) []string {
	parts := strings.Split(raw, ";")
	var out []string
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func isAlreadyExists(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "AlreadyExists") ||
		strings.Contains(err.Error(), "already exists")
}
