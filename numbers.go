package sahara

import (
	"fmt"
	"reflect"
	"time"
)

var (
	momentType = reflect.TypeFor[time.Time]()
	spanType   = reflect.TypeFor[time.Duration]()
)

func checkNumbers(holder any) error {
	return checkNumbersIn("", reflect.ValueOf(holder))
}

func checkNumber(name string, number int64) error {
	if number < 0 || number > integerMost {
		return fmt.Errorf("%w: %s is %d: the API takes a whole number from 0 to %d", ErrNotSent, name, number, int64(integerMost))
	}
	return nil
}

func checkNumbersIn(name string, value reflect.Value) error {
	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if value.Type() == spanType {
			return checkSpan(name, time.Duration(value.Int()))
		}
		return checkNumber(name, value.Int())
	case reflect.Pointer, reflect.Interface:
		if !value.IsNil() {
			return checkNumbersIn(name, value.Elem())
		}
	case reflect.Slice:
		if value.Type().Elem().Kind() == reflect.Uint8 {
			return nil
		}
		for i := range value.Len() {
			if err := checkNumbersIn(fmt.Sprintf("%s[%d]", name, i), value.Index(i)); err != nil {
				return err
			}
		}
	case reflect.Struct:
		return checkFields(name, value)
	}
	return nil
}

func checkFields(name string, value reflect.Value) error {
	if value.Type() == momentType {
		return checkMoment(name, value)
	}
	if name != "" {
		name += "."
	}
	for i := range value.NumField() {
		if err := checkNumbersIn(name+value.Type().Field(i).Name, value.Field(i)); err != nil {
			return err
		}
	}
	return nil
}

func checkSpan(name string, span time.Duration) error {
	if span < 0 {
		return fmt.Errorf("%w: %s is %v: the API takes no negative duration", ErrNotSent, name, span)
	}
	return nil
}

func checkMoment(name string, value reflect.Value) error {
	if !value.CanInterface() {
		return nil
	}
	moment := value.Interface().(time.Time)
	if !moment.IsZero() && (moment.Before(time.UnixMilli(0)) || moment.After(time.UnixMilli(integerMost))) {
		return fmt.Errorf("%w: %s is %v: the API takes no time before 1970 or after %d ms from it", ErrNotSent, name, moment, int64(integerMost))
	}
	return nil
}
