package sandbox

import "testing"

func TestContainerPids(t *testing.T) {
	for _, c := range []struct{ mem, want int }{
		{0, 64},
		{MinMemoryMiB, 512},
		{InstanceTypes["lite"].MemoryMiB, 1024},
		{InstanceTypes["basic"].MemoryMiB, MaxContainerPids},
		{InstanceTypes["standard-4"].MemoryMiB, MaxContainerPids},
	} {
		if got := ContainerPids(c.mem); got != c.want {
			t.Errorf("ContainerPids(%d) = %d, want %d", c.mem, got, c.want)
		}
	}
}
