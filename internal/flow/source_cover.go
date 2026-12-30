package flow

import (
	"errors"
	"net/http"
	"path/filepath"

	"go.senan.xyz/taglib"
)

// SourceCover reads the cover of a source file for a person to look at. It
// returns only the picture that the scan saved a hash of, so a changed or
// exchanged file gives no picture.
func (s *Store) SourceCover(id int64) (art []byte, mediaType string, err error) {
	j, err := s.Get(id)
	if err != nil {
		return nil, "", err
	}
	if j.Proposed.ArtworkBytes == 0 {
		return nil, "", errors.New("the source file has no cover")
	}
	f, err := openRegularMetadata(s.input, j.Source)
	if err != nil {
		return nil, "", withoutPath(err)
	}
	f.Close()
	if art, err = taglib.ReadImage(filepath.Join(s.InputPath, j.Source)); err != nil {
		return nil, "", errors.New("the cover of the source file cannot be read")
	}
	if len(art) != j.Proposed.ArtworkBytes || artworkHash(art) != j.Proposed.ArtworkSHA256 {
		return nil, "", errors.New("the source file changed after the scan")
	}
	switch mediaType = http.DetectContentType(art); mediaType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp":
		return art, mediaType, nil
	}
	return nil, "", errors.New("a browser cannot show the format of this cover")
}

// CoverBytes is the size of the cover that the scan found in the source file.
func (j Job) CoverBytes() int64 { return int64(j.Proposed.ArtworkBytes) }
