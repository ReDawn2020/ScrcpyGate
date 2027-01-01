// Package framebus connects explicitly mapped devices to local FrameBus endpoints.
package framebus

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
)

var errProtocol = errors.New("invalid FrameBus response")

// Directory never constructs a filesystem path from a browser supplied identifier.
func Directory(c *config.Config, address string) string {
	if (runtime.GOOS != "linux" && runtime.GOOS != "windows") || c == nil {
		return ""
	}
	return mapping(c, address)
}

// VideoAvailable enables the source selector only for mapped, supported devices.
func VideoAvailable(c *config.Config, address string) bool {
	return Directory(c, address) != "" && encoderAvailable()
}

func VideoEnabled(c *config.Config, address string) bool {
	return VideoAvailable(c, address) && videoSelected(c, address)
}

// VideoCodec is device-scoped; absent settings preserve the original H.264 path.
func VideoCodec(c *config.Config) string {
	codec := c.String("framebus_video_codec", "h264")
	if codec == "vp8" || codec == "vp9" {
		return codec
	}
	return "h264"
}

func videoSelected(c *config.Config, address string) bool {
	var defaults []string
	listed := json.Unmarshal([]byte(c.String("FRAMEBUS_VIDEO_DEVICES", "[]")), &defaults) == nil && slices.Contains(defaults, address)
	return c.Bool("framebus_video", listed)
}

func directoryKey(dir string) string {
	if strings.ContainsRune(dir, 0) {
		return ""
	}
	if runtime.GOOS == "windows" {
		// Require a drive-qualified local path. Reject UNC, device namespaces,
		// alternate data streams and Win32 aliases such as trailing dots.
		if len(dir) <= 3 || dir[1:3] != `:\` || !filepath.IsAbs(dir) || !filepath.IsLocal(dir[3:]) || filepath.Clean(dir) != dir {
			return ""
		}
		for part := range strings.SplitSeq(dir[3:], `\`) {
			if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
				return ""
			}
		}
		return strings.ToUpper(dir)
	}
	if !path.IsAbs(dir) || dir == "/" || path.Clean(dir) != dir {
		return ""
	}
	return dir
}

func mapping(c *config.Config, address string) string {
	raw := c.String("FRAMEBUS_DEVICES", "")
	if raw == "" || address == "" || address == "auto" {
		return ""
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	if !json.Valid([]byte(raw)) {
		return ""
	}
	if tok, e := dec.Token(); e != nil || tok != json.Delim('{') {
		return ""
	}
	seen, paths := map[string]bool{}, map[string]bool{}
	result := ""
	for dec.More() {
		k, e := dec.Token()
		key, ok := k.(string)
		var dir string
		if e != nil || !ok || key == "" || seen[key] || dec.Decode(&dir) != nil {
			return ""
		}
		kdir := directoryKey(dir)
		if kdir == "" || paths[kdir] {
			return ""
		}
		seen[key], paths[kdir] = true, true
		if key == address {
			result = dir
		}
	}
	return result
}

func header(b [56]byte) (int, int, uint32, error) {
	u := binary.BigEndian.Uint32
	w, h, f := u(b[4:]), u(b[8:]), u(b[20:])
	if string(b[:4]) != "FB02" || w == 0 || h == 0 || w > 8192 || h > 8192 || uint64(w)*uint64(h) > 16<<20 || u(b[12:]) != 3 || u(b[16:]) < w*4 || f & ^uint32(15) != 0 || f&2 != 0 && (f&4 == 0 || f&8 != 0) {
		return 0, 0, 0, errProtocol
	}
	return int(w), int(h), f, nil
}

// rgba copies the single packed RGB888 frame into an opaque PNG source.
func rgba(rgb []byte, w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, j := 0, 0; i < len(rgb); i, j = i+3, j+4 {
		img.Pix[j], img.Pix[j+1], img.Pix[j+2], img.Pix[j+3] = rgb[i], rgb[i+1], rgb[i+2], 255
	}
	return img
}
