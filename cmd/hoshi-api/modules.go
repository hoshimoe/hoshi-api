package main

import (
	"github.com/hoshimoe/hoshi-api/internal/module"
	"github.com/hoshimoe/hoshi-api/modules/image"
	"github.com/hoshimoe/hoshi-api/modules/music"
	"github.com/hoshimoe/hoshi-api/modules/tidbit"
	"github.com/hoshimoe/hoshi-api/modules/translate"
)

// registerModules assembles all compile-time API modules.
// To add a custom module, implement module.Module and register it here.
func registerModules() (*module.Registry, error) {
	reg := module.NewRegistry()
	builtins := []module.Module{
		image.New(),
		music.New(),
		tidbit.New(),
		translate.New(),
	}
	for _, m := range builtins {
		if err := reg.Register(m); err != nil {
			return nil, err
		}
	}
	return reg, nil
}
