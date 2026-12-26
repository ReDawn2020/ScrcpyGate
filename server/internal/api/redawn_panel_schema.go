package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
)

// ReDawn renders menu groups and fields in JSON member order. Keep that
// order separately, but only encode values left in the map by project.
type redawnSchemaObject struct {
	keys   []string
	fields M
}

func redawnFields(value any) M {
	if ordered, ok := value.(redawnSchemaObject); ok {
		return ordered.fields
	}
	obj, _ := value.(M)
	return obj
}

// Only schema.get needs ordered objects. json/v2 still decodes scalars and
// arrays, applying this same decoder to every object nested inside an array.
var redawnSchemaOrder = json.WithUnmarshalers(json.UnmarshalFromFunc(func(dec *jsontext.Decoder, out *any) error {
	if dec.PeekKind() != '{' {
		return errors.ErrUnsupported
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	obj := redawnSchemaObject{fields: M{}}
	for dec.PeekKind() != '}' {
		name, err := dec.ReadToken()
		if err != nil {
			return err
		}
		key := name.String()
		var value any
		if err := json.UnmarshalDecode(dec, &value); err != nil {
			return err
		}
		obj.keys = append(obj.keys, key)
		obj.fields[key] = value
	}
	_, err := dec.ReadToken()
	*out = obj
	return err
}))

func (obj redawnSchemaObject) MarshalJSONTo(enc *jsontext.Encoder) error {
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, key := range obj.keys {
		value, visible := obj.fields[key]
		if !visible {
			continue
		}
		if err := enc.WriteToken(jsontext.String(key)); err != nil {
			return err
		}
		if err := json.MarshalEncode(enc, value); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}
