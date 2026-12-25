package models4sportius

import (
	"fmt"
	"reflect"
	"testing"
)

// fill sets every field reachable from v to a distinct non-zero value, so a
// field added to a record later is covered without touching this test.
func fill(v reflect.Value, seed *int) {
	*seed++
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			fill(v.Field(i), seed)
		}
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), seed)
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(key, seed)
		fill(value, seed)
		v.SetMapIndex(key, value)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), seed)
	case reflect.String:
		v.SetString(fmt.Sprint("value-", *seed))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int:
		v.SetInt(int64(*seed))
	case reflect.Uint64:
		v.SetUint(uint64(*seed))
	case reflect.Float64:
		v.SetFloat(float64(*seed))
	default:
		panic("fill: unsupported kind " + v.Kind().String())
	}
}

// requireNothingShared fails when two equal values reach the same memory.
func requireNothingShared(t *testing.T, path string, a, b reflect.Value) {
	t.Helper()
	switch a.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if a.Pointer() == b.Pointer() {
			t.Errorf("%s is shared with the original", path)
		}
	}
	switch a.Kind() {
	case reflect.Struct:
		for i := range a.NumField() {
			requireNothingShared(t, path+"."+a.Type().Field(i).Name, a.Field(i), b.Field(i))
		}
	case reflect.Pointer:
		requireNothingShared(t, path, a.Elem(), b.Elem())
	case reflect.Map:
		for _, key := range a.MapKeys() {
			requireNothingShared(t, path+"[]", a.MapIndex(key), b.MapIndex(key))
		}
	case reflect.Slice:
		for i := range a.Len() {
			requireNothingShared(t, path+"[]", a.Index(i), b.Index(i))
		}
	}
}

func testClone[T any](t *testing.T, clone func(T) T) {
	t.Run(reflect.TypeFor[T]().Name(), func(t *testing.T) {
		var original T
		fill(reflect.ValueOf(&original).Elem(), new(int))
		copied := clone(original)
		if !reflect.DeepEqual(copied, original) {
			t.Fatalf("clone = %+v, want %+v", copied, original)
		}
		requireNothingShared(t, "record", reflect.ValueOf(copied), reflect.ValueOf(original))

		var zero T
		empty := reflect.ValueOf(clone(zero))
		for i := range empty.NumField() {
			field, name := empty.Field(i), empty.Type().Field(i).Name
			if field.Kind() == reflect.Map {
				if field.IsNil() || field.Len() != 0 {
					t.Errorf("empty record: %s = %v, want an empty writable map", name, field)
				}
			} else if !field.IsZero() {
				t.Errorf("empty record: %s = %v, want zero", name, field)
			}
		}
	})
}

func TestClonesAreCompleteAndIndependent(t *testing.T) {
	testClone(t, ClonePersonalProfileRecord)
	testClone(t, CloneTeamSearchRecord)
	testClone(t, CloneClubSearchRecord)
	testClone(t, CloneTeamRecord)
	testClone(t, CloneClubRecord)
	testClone(t, CloneInvitationRecord)
}
