package main

import (
	"log"

	"njk_go/internal/config"

	"gorm.io/driver/postgres"
	"gorm.io/gen"
	"gorm.io/gorm"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	db, err := gorm.Open(postgres.Open(cfg.DSN()), &gorm.Config{})
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}

	g := gen.NewGenerator(gen.Config{
		OutPath:       "./internal/dal/query",
		ModelPkgPath:  "./internal/dal/model",
		Mode:          gen.WithDefaultQuery | gen.WithQueryInterface,
		FieldNullable: true,
	})
	g.UseDB(db)
	// Only generate the tables used by the backend, regardless of other tables in the database.
	for _, table := range []string{
		"at_user", "emoji_like", "face", "group", "group_context",
		"image", "img_whitelist", "meme", "message", "user",
	} {
		g.ApplyBasic(g.GenerateModel(table))
	}
	g.Execute()
}
