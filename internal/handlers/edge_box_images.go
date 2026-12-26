package handlers

import (
	_ "embed"
	"regexp"
)

//go:embed edgebox/docker-compose.yml
var edgeBoxImagesFile string

// edgeBoxImages maps each third-party service of a box to its image. They are
// pinned: with a floating tag a box keeps whatever was downloaded on the day of its
// install, and two boxes of one release run different brokers.
var edgeBoxImages = func() map[string]string {
	images := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^  ([a-z]+):\n    image: (\S+)$`).FindAllStringSubmatch(edgeBoxImagesFile, -1) {
		images[m[1]] = m[2]
	}
	return images
}()

// Image is the pinned image of a third-party service, for the installer's templates.
func (installerData) Image(service string) string { return edgeBoxImages[service] }
