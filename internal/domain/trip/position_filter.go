package trip

import "time"

type PositionFilter struct {
	From  *time.Time
	To    *time.Time
	Limit int32
}

func (f PositionFilter) Validate() error {
	if f.Limit < 0 {
		return &ValidationError{Field: "limit", Message: "must not be negative"}
	}
	if f.From != nil && f.To != nil && f.From.After(*f.To) {
		return &ValidationError{Field: "from", Message: "must not be after to"}
	}
	return nil
}
