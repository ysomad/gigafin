// Package api embeds the OpenAPI spec of the gigafin API and the Scalar page rendering it.
package api

import "embed"

//go:embed openapi.yaml
var FS embed.FS

//go:embed docs
var DocsFS embed.FS
