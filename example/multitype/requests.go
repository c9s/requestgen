// Package multitype generates several request types into one file, as a
// regression test for -type with a comma-separated list.
package multitype

import (
	"net/url"
	"time"

	"github.com/c9s/requestgen"
	"github.com/google/uuid"
)

//go:generate go run ../../cmd/requestgen -type ARequest,BRequest,CRequest,DRequest -url /x
type ARequest struct {
	client requestgen.APIClient
	symbol string `param:"symbol"`
}

type BRequest struct {
	client requestgen.APIClient
	ids    []uuid.UUID `param:"ids"`
	urls   []*url.URL  `param:"urls"`
	since  time.Time   `param:"since"`
}

type SideType string

const (
	SideTypeBuy  SideType = "buy"
	SideTypeSell SideType = "sell"
)

type CRequest struct {
	side SideType `param:"side"`
}

type DRequest struct {
	side SideType `param:"side"`
}
