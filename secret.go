package sahara

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
)

const inPlaceOfASecret = "<secret>"

// Secret is text that is never printed, also not as JSON. Convert it to a string to use it.
type Secret string

// Format prints a placeholder for the secret.
func (Secret) Format(state fmt.State, _ rune) {
	io.WriteString(state, inPlaceOfASecret)
}

// MarshalJSON writes a placeholder for the secret.
func (Secret) MarshalJSON() ([]byte, error) {
	return json.Marshal(inPlaceOfASecret)
}

var secretType = reflect.TypeFor[Secret]()

func withSecretsAsText(body any) any {
	return secretsAsText(reflect.ValueOf(body)).Interface()
}

func secretsAsText(value reflect.Value) reflect.Value {
	if value.Type() == secretType {
		return reflect.ValueOf(value.String())
	}
	if !holdsSecret(value.Type()) {
		return value
	}
	fields := make([]reflect.StructField, value.NumField())
	texts := make([]reflect.Value, value.NumField())
	for i := range fields {
		texts[i] = secretsAsText(value.Field(i))
		fields[i] = value.Type().Field(i)
		fields[i].Type = texts[i].Type()
	}
	open := reflect.New(reflect.StructOf(fields)).Elem()
	for i, text := range texts {
		open.Field(i).Set(text)
	}
	return open
}

func holdsSecret(kind reflect.Type) bool {
	if kind.Kind() != reflect.Struct {
		return kind == secretType
	}
	for i := range kind.NumField() {
		if holdsSecret(kind.Field(i).Type) {
			return true
		}
	}
	return false
}
