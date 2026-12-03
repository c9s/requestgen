package main

import (
	"go/types"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Types are built by hand so buildField can be tested without loading packages.
var (
	stringType = types.Typ[types.String]
	intType    = types.Typ[types.Int]
	timeType   = types.NewNamed(types.NewTypeName(0, types.NewPackage("time", "time"), "Time", nil), types.NewStruct(nil, nil), nil)
	apiPkg     = types.NewPackage("example.com/api", "api")
	sideType   = types.NewNamed(types.NewTypeName(0, apiPkg, "SideType", nil), stringType, nil)
)

func Test_buildField(t *testing.T) {
	t.Run("required string", func(t *testing.T) {
		f, imports, err := buildField(fieldSpec{Name: "symbol", Type: stringType, Tag: "`param:\"symbol,required\"`"}, "r", enumIndex{})
		assert.NoError(t, err)
		assert.Empty(t, imports)
		if assert.NotNil(t, f) {
			assert.Equal(t, "symbol", f.Name)
			assert.Equal(t, "r", f.ReceiverName)
			assert.Equal(t, "Symbol", f.SetterName)
			assert.Equal(t, "symbol", f.JsonKey)
			assert.True(t, f.Required)
			assert.True(t, f.IsString)
			assert.False(t, f.Optional)
			assert.False(t, f.IsPointer)
			assert.Equal(t, stringType, f.ArgType)
			assert.Nil(t, f.ValidValues)
		}
	})

	t.Run("pointer is optional", func(t *testing.T) {
		f, _, err := buildField(fieldSpec{Name: "price", Type: types.NewPointer(stringType), Tag: "`param:\"price,omitempty\"`"}, "r", enumIndex{})
		assert.NoError(t, err)
		if assert.NotNil(t, f) {
			assert.True(t, f.Optional)
			assert.True(t, f.IsPointer)
			assert.Equal(t, stringType, f.ArgType)
			assert.Equal(t, stringType, f.ArgElemType)
		}
	})

	t.Run("slice gets an adder", func(t *testing.T) {
		f, _, err := buildField(fieldSpec{Name: "ids", Type: types.NewSlice(intType), Tag: "`param:\"ids,query\"`"}, "r", enumIndex{})
		assert.NoError(t, err)
		if assert.NotNil(t, f) {
			assert.True(t, f.IsSlice)
			assert.True(t, f.IsQuery)
			assert.Equal(t, "AddIds", f.AdderName)
			assert.Equal(t, intType, f.ArgElemType)
		}
	})

	t.Run("custom key and slug", func(t *testing.T) {
		f, _, err := buildField(fieldSpec{Name: "accountID", Type: stringType, Tag: "`param:\"account_id,slug\"`"}, "r", enumIndex{})
		assert.NoError(t, err)
		if assert.NotNil(t, f) {
			assert.Equal(t, "account_id", f.JsonKey)
			assert.True(t, f.IsSlug)
		}
	})

	t.Run("time in milliseconds with default valuer", func(t *testing.T) {
		f, imports, err := buildField(fieldSpec{Name: "startTime", Type: types.NewPointer(timeType), Tag: "`param:\"startTime,milliseconds\" defaultValuer:\"now()\" timeFormat:\"RFC3339\"`"}, "r", enumIndex{})
		assert.NoError(t, err)
		assert.Equal(t, []string{"time", "strconv", "time"}, imports)
		if assert.NotNil(t, f) {
			assert.True(t, f.IsTime)
			assert.True(t, f.IsMillisecondsTime)
			assert.Equal(t, "now()", f.DefaultValuer)
			assert.Equal(t, time.RFC3339, f.TimeFormat)
		}
	})

	t.Run("valid values and default from tags", func(t *testing.T) {
		f, _, err := buildField(fieldSpec{Name: "level", Type: intType, Tag: "`param:\"level\" validValues:\"1,2\" default:\"1\"`"}, "r", enumIndex{})
		assert.NoError(t, err)
		if assert.NotNil(t, f) {
			assert.Equal(t, []int{1, 2}, f.ValidValues)
			assert.Equal(t, 1, f.Default)
		}
	})

	t.Run("valid values from enum constants", func(t *testing.T) {
		enums := enumIndex{names: map[string][]Literal{"example.com/api.SideType": {"SideTypeBuy", "SideTypeSell"}}}
		f, _, err := buildField(fieldSpec{Name: "side", Type: sideType, Tag: "`param:\"side\"`"}, "r", enums)
		assert.NoError(t, err)
		if assert.NotNil(t, f) {
			assert.Equal(t, []Literal{"SideTypeBuy", "SideTypeSell"}, f.ValidValues)
		}
	})

	t.Run("validValues tag wins over enum constants", func(t *testing.T) {
		enums := enumIndex{names: map[string][]Literal{"example.com/api.SideType": {"SideTypeBuy"}}}
		f, _, err := buildField(fieldSpec{Name: "side", Type: sideType, Tag: "`param:\"side\" validValues:\"buy\"`"}, "r", enums)
		assert.NoError(t, err)
		if assert.NotNil(t, f) {
			assert.Equal(t, []string{"buy"}, f.ValidValues)
		}
	})

	t.Run("no param tag", func(t *testing.T) {
		f, imports, err := buildField(fieldSpec{Name: "symbol", Type: stringType, Tag: "`json:\"symbol\"`"}, "r", enumIndex{})
		assert.NoError(t, err)
		assert.Nil(t, f)
		assert.Nil(t, imports)
	})

	errorCases := []struct {
		name string
		spec fieldSpec
	}{
		{name: "malformed tag", spec: fieldSpec{Name: "symbol", Type: stringType, Tag: "`param:symbol`"}},
		{name: "milliseconds on non-time", spec: fieldSpec{Name: "ts", Type: intType, Tag: "`param:\"ts,milliseconds\"`"}},
		{name: "unknown default valuer", spec: fieldSpec{Name: "id", Type: stringType, Tag: "`param:\"id\" defaultValuer:\"random()\"`"}},
		{name: "invalid int validValues", spec: fieldSpec{Name: "level", Type: intType, Tag: "`param:\"level\" validValues:\"1,x\"`"}},
		{name: "invalid int default", spec: fieldSpec{Name: "level", Type: intType, Tag: "`param:\"level\" default:\"x\"`"}},
	}

	for _, tt := range errorCases {
		t.Run(tt.name, func(t *testing.T) {
			f, _, err := buildField(tt.spec, "r", enumIndex{})
			assert.Error(t, err)
			assert.Contains(t, err.Error(), tt.spec.Name)
			assert.Nil(t, f)
		})
	}
}

func Test_enumIndex_validValues(t *testing.T) {
	sideKey := "example.com/api.SideType"
	levelType := types.NewNamed(types.NewTypeName(0, apiPkg, "Level", nil), intType, nil)

	assert.Nil(t, enumIndex{}.validValues(sideType))
	assert.Equal(t, []string{`"buy"`}, enumIndex{strings: map[string][]string{sideKey: {`"buy"`}}}.validValues(sideType))
	assert.Equal(t, []int64{1}, enumIndex{ints: map[string][]int64{"example.com/api.Level": {1}}}.validValues(levelType))
	// strings are only consulted for string types
	assert.Nil(t, enumIndex{strings: map[string][]string{"example.com/api.Level": {"x"}}}.validValues(levelType))
}
