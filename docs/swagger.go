package docs

import (
	_ "embed"

	"github.com/swaggo/swag"
)

//go:embed swagger.json
var document string

type specification string

func (s specification) ReadDoc() string {
	return string(s)
}

func init() {
	swag.Register(swag.Name, specification(document))
}
