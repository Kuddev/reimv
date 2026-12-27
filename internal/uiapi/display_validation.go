package uiapi

import (
	"errors"
	"path/filepath"
	"strings"
)

func (d FrameDescriptor) ValidLayout() bool {
	if d.Width == 0 || d.Width > 8192 || d.Height == 0 || d.Height > 8192 || d.Format != FrameBGRA8 {
		return false
	}
	switch d.ABIVersion {
	case FrameABIVersion:
		return d.Stride == (d.Width*4+63)&^63
	case FramePackedABI:
		return d.Stride == d.Width*4 && d.Stride%64 != 0
	}
	return false
}

func (d FrameDescriptor) Validate() error {
	if d.Path == "" || len(d.Path) > 4096 || strings.IndexByte(d.Path, 0) >= 0 || !filepath.IsAbs(d.Path) || filepath.Clean(d.Path) != d.Path {
		return errors.New("invalid shared frame path")
	}
	if d.Generation == 0 || d.Sequence == 0 || d.Revision == 0 {
		return errors.New("invalid shared frame version or identity")
	}
	if !d.ValidLayout() {
		return errors.New("invalid shared frame dimensions or stride")
	}
	return nil
}
