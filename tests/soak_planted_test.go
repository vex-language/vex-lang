package tests

import (
	"testing"
	"time"
)

func TestSoakPlantedCrash(t *testing.T) {
	x := 1
	t.Errorf("planted crash at %p", &x)
}

func TestSoakPlantedKnown(t *testing.T) {
	t.Errorf("planted known limit after 3m0s")
}

func TestSoakPlantedHang(t *testing.T) {
	time.Sleep(10 * time.Minute)
}
