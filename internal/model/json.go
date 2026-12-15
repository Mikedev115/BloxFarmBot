package model

import "encoding/json"

// Loading starts from defaults, so a config written by an older version (missing fields) still produces
// a valid, runnable value instead of zeros. Wrong-typed fields make the load fail (the caller falls back to .bak).

func (p *Plan) UnmarshalJSON(b []byte) error {
	type alias Plan
	a := alias(DefaultPlan())
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*p = Plan(a)
	return nil
}

func (j *Job) UnmarshalJSON(b []byte) error {
	type alias Job
	a := alias(DefaultJob("", "", ""))
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*j = Job(a)
	return nil
}

func (s *Settings) UnmarshalJSON(b []byte) error {
	type alias Settings
	a := alias(DefaultSettings())
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*s = Settings(a)
	return nil
}
