package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	svc := NewFlakelabService()

	app := application.New(application.Options{
		Name:        "flakelab",
		Description: "Dark Developer Workbench for Flaky Test Diagnosis",
		Services: []application.Service{
			application.NewService(svc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	svc.setApp(app)

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "flakelab — Flaky Test Diagnostic Workbench",
		Width:            1440,
		Height:           920,
		MinWidth:         1100,
		MinHeight:        720,
		BackgroundColour: application.NewRGB(15, 23, 42),
		URL:              "/",
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
