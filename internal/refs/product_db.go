package refs

import (
	"encoding/binary"
	"path/filepath"
	"strings"
)

// Product.db is a protobuf Database. Limit extraction to
// Database.productInstall(1) -> ProductInstall.settings(3) -> UserSettings.install_path(1).
// Unknown schema, truncated records or conflicting installations are unconfirmed.
// Field reference: https://github.com/overtools/TACTLib/blob/master/TACTLib/Agent/Protobuf/ProtoDatabase.cs
func registeredOverwatchPath(raw []byte, target string) bool {
	if !filepath.IsAbs(target) {
		return false
	}
	found := false
	ok := visitBytes(raw, func(id uint64, entry []byte) bool {
		if id != 1 {
			return true
		}
		var code, uid string
		var settings []byte
		seenUID, seenCode, seenSettings := false, false, false
		if !visitBytes(entry, func(field uint64, value []byte) bool {
			switch field {
			case 1:
				if seenUID {
					return false
				}
				seenUID = true
				uid = string(value)
			case 2:
				if seenCode {
					return false
				}
				seenCode = true
				code = string(value)
			case 3:
				if seenSettings {
					return false
				}
				seenSettings = true
				settings = value
			}
			return true
		}) {
			return false
		}
		if code == "" {
			code = uid
		}
		if !strings.EqualFold(code, "pro") {
			return true
		}
		var path string
		seenPath := false
		if !visitBytes(settings, func(field uint64, value []byte) bool {
			if field == 1 {
				if seenPath {
					return false
				}
				seenPath = true
				path = string(value)
			}
			return true
		}) || path == "" || !strings.EqualFold(filepath.Clean(path), filepath.Clean(target)) {
			return false
		}
		found = true
		return true
	})
	return ok && found
}

// Visit length-delimited fields only. Skip numeric protobuf fields without
// retaining their contents. Groups and malformed wire data are rejected.
func visitBytes(data []byte, visit func(uint64, []byte) bool) bool {
	for len(data) > 0 {
		tag, n := binary.Uvarint(data)
		if n <= 0 || tag>>3 == 0 || tag>>3 > 0x1fffffff {
			return false
		}
		data = data[n:]
		var size uint64
		switch tag & 7 {
		case 0:
			_, n = binary.Uvarint(data)
			if n <= 0 {
				return false
			}
			size = uint64(n)
		case 1:
			size = 8
		case 2:
			size, n = binary.Uvarint(data)
			if n <= 0 {
				return false
			}
			data = data[n:]
		case 5:
			size = 4
		default:
			return false
		}
		if size > uint64(len(data)) {
			return false
		}
		if tag&7 == 2 && !visit(tag>>3, data[:size]) {
			return false
		}
		data = data[size:]
	}
	return true
}
