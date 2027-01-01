// Package icon holds Yggdrasil's icon for the window and the applications
// menu. build.py makes the PNG files from the SVGs.
package icon

import (
	"embed"
	"fmt"
	"path/filepath"
)

// Name is what the desktop entry asks for. The mesh network called Yggdrasil
// may have an icon of the plain name.
const Name = "yggdrasil-passwords"

//go:embed yggdrasil-medium.svg yggdrasil-16.png yggdrasil-24.png yggdrasil-32.png yggdrasil-48.png yggdrasil-64.png yggdrasil-128.png yggdrasil-256.png
var files embed.FS

// Sizes are the widths of the PNG files. Up to 64 they show simpler drawings.
var Sizes = []int{16, 24, 32, 48, 64, 128, 256}

func PNG(size int) []byte { return read(fmt.Sprintf("yggdrasil-%d.png", size)) }

// File is one file of an icon theme, with its path inside the theme's folder.
type File struct {
	Path string
	Body []byte
}

// Theme uses the medium drawing for the sizes in between, such as 40 in a menu.
func Theme() []File {
	var out []File
	for _, n := range Sizes {
		out = append(out, File{filepath.Join(fmt.Sprintf("%dx%d", n, n), "apps", Name+".png"), PNG(n)})
	}
	return append(out, File{filepath.Join("scalable", "apps", Name+".svg"), read("yggdrasil-medium.svg")})
}

func read(name string) []byte {
	b, err := files.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return b
}
