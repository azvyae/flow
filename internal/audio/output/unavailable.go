package output

import (
	"context"

	"github.com/azvyae/swara/internal/core"
)

// Unavailable stands in for an audio system that could not be reached, so
// that the library stays usable: every attempt to play returns err.
func Unavailable(err error) Backend { return unavailable{err} }

type unavailable struct{ err error }

func (unavailable) Name() string { return "unavailable" }
func (unavailable) Close() error { return nil }

func (u unavailable) Open(context.Context, Config) (Stream, error) { return nil, u.err }

func (u unavailable) Devices(context.Context) ([]core.OutputDevice, error) { return nil, u.err }

func (u unavailable) Watch(context.Context) (<-chan []core.OutputDevice, error) { return nil, u.err }
