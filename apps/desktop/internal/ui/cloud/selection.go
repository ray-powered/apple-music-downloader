package cloud

import (
	"github.com/SyngUp/amcore-hiro-go/cloudlibrary"
)

// PickedAudioFile represents one local audio file picked or dropped for Apple
// Music Cloud Library upload. Native desktop builds supply Path (streamed
// lazily from disk); browser/Wasm builds and tests supply Data in memory.
type PickedAudioFile struct {
	Name       string
	Path       string
	Data       []byte
	Size       int64
	SHA256Hex  string
	Probed     cloudlibrary.UploadMetadata
	HasArtwork bool
	Artwork    []byte
}

// AudioSelection is the normalized result of selecting files, choosing an
// album folder, or dropping files/folders from the OS.
type AudioSelection struct {
	Files       []PickedAudioFile
	FolderName  string
	FolderCover []byte
	Skipped     int
	Truncated   bool
	Err         string
}
