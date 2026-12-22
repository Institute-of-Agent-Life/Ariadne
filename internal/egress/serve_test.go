package egress_test

import (
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

func init() { egress.Serve = serve.Run }
