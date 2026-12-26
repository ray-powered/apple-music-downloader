package uikit

// Screen is a page of the main window.
type Screen int

// Screens. Home, the zero Screen, is the one the window opens on.
const (
	ScreenHome Screen = iota
	ScreenQueue
	ScreenSettings
	// ScreenAlbum is the one page of an album and of a download (OpenAlbum,
	// OpenJob).
	ScreenAlbum
	// ScreenSetup checks and installs what a mode needs (OpenSetup).
	ScreenSetup
	// ScreenLibrary is amdl's records and the Apple Music library.
	ScreenLibrary
	// ScreenRecognize identifies songs from audio clips.
	ScreenRecognize
)
