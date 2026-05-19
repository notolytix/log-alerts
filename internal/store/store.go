package store

import (
	"time"
)

type LookBackStore interface {
	Read() (time.Time, error)
	Write(t time.Time) error
}
