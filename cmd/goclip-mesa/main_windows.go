//go:build windows && amd64 && mesa

// The Mesa launcher runs the embedded Windows GUI with native OpenGL or LLVMpipe.
package main

import (
	"embed"
	"errors"
	"io/fs"
	"log"
	"os"

	"goclip/config"
	"goclip/internal/mesalaunch"
	"goclip/localization"

	"golang.org/x/sys/windows"
)

//go:embed payload/goclip-windows-amd64.exe payload/opengl32.dll payload/libgallium_wgl.dll payload/third-party-notices/*
var bundle embed.FS

var version = "dev"

func run() error {
	cache, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return errors.Join(mesalaunch.ErrStage, err)
	}
	payload, err := fs.Sub(bundle, "payload")
	if err != nil {
		return errors.Join(mesalaunch.ErrStage, err)
	}
	return mesalaunch.Run(cache, version, payload)
}

func main() {
	if err := run(); err != nil {
		showLaunchError(err)
		os.Exit(1)
	}
}

func showLaunchError(launchErr error) {
	if err := config.Load(); err != nil {
		log.Print("Mesa launcher: could not read goclip language preference")
	}
	language := config.Get().Language
	if language == "" {
		language = localization.DetectSystemLanguage()
	}
	labels := localization.Labels(language)
	message := labels.LaunchAppFailed
	switch {
	case errors.Is(launchErr, mesalaunch.ErrStage):
		message = labels.LaunchStageFailed
	case errors.Is(launchErr, mesalaunch.ErrNativeProbe):
		message = labels.LaunchNativeProbeFailed
	case errors.Is(launchErr, mesalaunch.ErrMesaProbe):
		message = labels.LaunchMesaProbeFailed
	case !errors.Is(launchErr, mesalaunch.ErrApp) && errors.Is(launchErr, mesalaunch.ErrCleanup):
		message = labels.LaunchCleanupFailed
	}
	log.Print(message)
	if errors.Is(launchErr, mesalaunch.ErrCleanup) && message != labels.LaunchCleanupFailed {
		log.Print(labels.LaunchCleanupFailed)
	}
	if _, err := windows.MessageBox(0, windows.StringToUTF16Ptr(message), windows.StringToUTF16Ptr(labels.AppTitle), windows.MB_OK|windows.MB_ICONERROR); err != nil {
		log.Printf("Mesa launcher: could not show the startup error: %v", err)
	}
}
