package signozjsonvaluenormalizerprocessor

import (
	"errors"
	"fmt"
	"slices"
)

type Field string

const (
	FieldBody       Field = "body"
	FieldAttributes Field = "attributes"
	// FieldScope is the instrumentation scope's attributes.
	FieldScope Field = "scope"
)

var (
	logsFields   = []Field{FieldBody, FieldAttributes}
	tracesFields = []Field{FieldAttributes, FieldScope}
)

type Config struct {
	Logs   SignalConfig `mapstructure:"logs"`
	Traces SignalConfig `mapstructure:"traces"`
}

type SignalConfig struct {
	Fields []Field `mapstructure:"fields"`
}

func (c *Config) Validate() error {
	return errors.Join(
		validateFields("logs", c.Logs.Fields, logsFields),
		validateFields("traces", c.Traces.Fields, tracesFields),
	)
}

func validateFields(signal string, fields, allowed []Field) error {
	var errs []error
	for _, field := range fields {
		if !slices.Contains(allowed, field) {
			errs = append(errs, fmt.Errorf("invalid %s.fields entry %q: must be one of %q", signal, field, allowed))
		}
	}
	return errors.Join(errs...)
}
