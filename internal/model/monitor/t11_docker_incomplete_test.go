package monitor

import (
	"fmt"
	"strings"
	"testing"
)

// A truncated or unreadable container list must be flagged by a field: Note is
// display text that a later image section may overwrite.
func TestDockerContainersIncompleteSurvivesLaterNotes(t *testing.T) {
	d := &DockerInfo{}
	d.parse("@@DOCKER_CONTAINERS", "not json")
	if !d.ContainersIncomplete {
		t.Fatal("an unreadable container row did not mark the list incomplete")
	}
	d.parse("@@DOCKER_IMAGES", "also not json")
	if !d.ContainersIncomplete || !strings.Contains(d.Note, "镜像") {
		t.Fatalf("flag = %v, note = %q", d.ContainersIncomplete, d.Note)
	}
	complete := &DockerInfo{}
	complete.parse("@@DOCKER_CONTAINERS", `{"ID":"abc"}`)
	if complete.ContainersIncomplete {
		t.Fatal("a readable list was marked incomplete")
	}
}

// Only a truncated container list can hide project members; a long image list
// must not stop a compose update.
func TestDockerTruncationFlagsOnlyContainers(t *testing.T) {
	images := &DockerInfo{}
	for i := 0; i <= 1024; i++ {
		images.parse("@@DOCKER_IMAGES", fmt.Sprintf(`{"ID":"img%d"}`, i))
	}
	if images.ContainersIncomplete || len(images.Images) != 1024 || !strings.Contains(images.Note, "镜像") {
		t.Fatalf("image truncation: flag = %v, images = %d, note = %q", images.ContainersIncomplete, len(images.Images), images.Note)
	}
	containers := &DockerInfo{}
	for i := 0; i <= 1024; i++ {
		containers.parse("@@DOCKER_CONTAINERS", fmt.Sprintf(`{"ID":"c%d"}`, i))
	}
	if !containers.ContainersIncomplete || len(containers.Containers) != 1024 {
		t.Fatalf("container truncation: flag = %v, containers = %d", containers.ContainersIncomplete, len(containers.Containers))
	}
}
