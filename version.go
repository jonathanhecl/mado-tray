package main

// Build-time metadata, stamped via -ldflags by build.sh / release.sh:
//
//	wails build -ldflags "-X main.Version=... -X main.Commit=... -X main.BuildDate=..."
//
// When built without ldflags (e.g. plain `go build`), the dev defaults
// below apply so the UI can still tell the binary was not stamped.
var (
	Version   = "dev"
	Commit    = "none"
	BuildDate = "unknown"
)

// VersionInfo describes which build of Mado-Tray is running. It is exposed
// to the frontend so users can confirm they are running the latest build.
type VersionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
}

// GetVersionInfo returns the stamped build metadata.
func GetVersionInfo() VersionInfo {
	return VersionInfo{
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
	}
}

// GetVersion is the Wails-bound method used by the frontend footer.
func (a *App) GetVersion() (VersionInfo, error) {
	return GetVersionInfo(), nil
}
