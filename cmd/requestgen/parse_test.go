package main

import (
	"go/types"
	"testing"
	"time"

	"github.com/fatih/structtag"
	"github.com/stretchr/testify/assert"
	"golang.org/x/time/rate"
)

func Test_parseRateLimiter(t *testing.T) {
	tests := []struct {
		in        string
		wantRate  rate.Limit
		wantBurst int64
		wantErr   bool
	}{
		{in: "3+2/1s", wantRate: rate.Every(500 * time.Millisecond), wantBurst: 3},
		{in: "5+10/2s", wantRate: rate.Every(200 * time.Millisecond), wantBurst: 5},
		{in: "2+100/500ms", wantRate: rate.Every(5 * time.Millisecond), wantBurst: 2},
		{in: "1+0/1s", wantErr: true},
		{in: "3/1s", wantErr: true},
		{in: "3+2/1m", wantErr: true},
		{in: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			r, burst, err := parseRateLimiter(tt.in)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			assert.NoError(t, err)
			assert.Equal(t, tt.wantRate, r)
			assert.Equal(t, tt.wantBurst, burst)
		})
	}
}

func Test_fieldNames(t *testing.T) {
	tests := []struct {
		name                      string
		setter, adder, defaultKey string
	}{
		{name: "clientOrderID", setter: "ClientOrderID", adder: "AddClientOrderID", defaultKey: "clientOrderID"},
		{name: "symbol", setter: "Symbol", adder: "AddSymbol", defaultKey: "symbol"},
		{name: "Symbol", setter: "SetSymbol", adder: "Addsymbol", defaultKey: "symbol"},
		{name: "OrderType", setter: "SetOrderType", adder: "AddorderType", defaultKey: "orderType"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setter, adder, key := fieldNames(tt.name)
			assert.Equal(t, tt.setter, setter)
			assert.Equal(t, tt.adder, adder)
			assert.Equal(t, tt.defaultKey, key)
		})
	}
}

func Test_parseFieldTags(t *testing.T) {
	t.Run("no param tag", func(t *testing.T) {
		ft, err := parseFieldTags("`json:\"symbol\"`")
		assert.NoError(t, err)
		assert.Nil(t, ft)
	})

	t.Run("malformed tag", func(t *testing.T) {
		_, err := parseFieldTags("`param:symbol`")
		assert.Error(t, err)
	})

	t.Run("options", func(t *testing.T) {
		ft, err := parseFieldTags("`param:\"startTime,required,query,milliseconds\" defaultValuer:\"now()\" timeFormat:\"RFC3339\"`")
		assert.NoError(t, err)
		if assert.NotNil(t, ft) {
			assert.Equal(t, "startTime", ft.Key)
			assert.True(t, ft.Required)
			assert.True(t, ft.Query)
			assert.False(t, ft.Slug)
			assert.True(t, ft.Milliseconds)
			assert.False(t, ft.Seconds)
			assert.Equal(t, "now()", ft.DefaultValuer)
			assert.Equal(t, time.RFC3339, ft.TimeFormat)
		}
	})

	t.Run("empty key keeps default", func(t *testing.T) {
		ft, err := parseFieldTags("`param:\",slug\"`")
		assert.NoError(t, err)
		if assert.NotNil(t, ft) {
			assert.Equal(t, "", ft.Key)
			assert.True(t, ft.Slug)
		}
	})
}

func Test_fieldTags_validate(t *testing.T) {
	tests := []struct {
		name    string
		tags    fieldTags
		isTime  bool
		wantErr bool
	}{
		{name: "plain", tags: fieldTags{}},
		{name: "milliseconds on time", tags: fieldTags{Milliseconds: true}, isTime: true},
		{name: "milliseconds on non-time", tags: fieldTags{Milliseconds: true}, wantErr: true},
		{name: "seconds on non-time", tags: fieldTags{Seconds: true}, wantErr: true},
		{name: "uuid valuer", tags: fieldTags{DefaultValuer: "uuid()"}},
		{name: "method valuer", tags: fieldTags{DefaultValuer: "method"}},
		{name: "unknown valuer", tags: fieldTags{DefaultValuer: "random()"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.tags.validate(tt.isTime)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func Test_fieldTags_imports(t *testing.T) {
	assert.Empty(t, (&fieldTags{}).imports(false))
	assert.Equal(t, []string{"time"}, (&fieldTags{}).imports(true))
	assert.Equal(t, []string{"time", "strconv"}, (&fieldTags{Seconds: true}).imports(true))
	assert.Equal(t, []string{"time"}, (&fieldTags{DefaultValuer: "now()"}).imports(false))
	assert.Equal(t, []string{"github.com/google/uuid"}, (&fieldTags{DefaultValuer: "uuid"}).imports(false))
}

func Test_outputFileName(t *testing.T) {
	assert.Equal(t, "api/place_order_request_requestgen.go", outputFileName("./api", "PlaceOrderRequest"))
	assert.Equal(t, "no_param_request_requestgen.go", outputFileName(".", "NoParamRequest"))
}

func Test_parseValidValuesTag(t *testing.T) {
	parse := func(raw string) *structtag.Tags {
		tags, err := structtag.Parse(raw)
		assert.NoError(t, err)
		return tags
	}

	t.Run("int", func(t *testing.T) {
		v, err := parseValidValuesTag(parse(`validValues:"1,2,3"`), "level", types.Int)
		assert.NoError(t, err)
		assert.Equal(t, []int{1, 2, 3}, v)
	})

	t.Run("invalid int", func(t *testing.T) {
		_, err := parseValidValuesTag(parse(`validValues:"1,x"`), "level", types.Int)
		assert.Error(t, err)
	})

	t.Run("string", func(t *testing.T) {
		v, err := parseValidValuesTag(parse(`validValues:"buy,sell"`), "side", types.String)
		assert.NoError(t, err)
		assert.Equal(t, []string{"buy", "sell"}, v)
	})

	t.Run("no tag", func(t *testing.T) {
		v, err := parseValidValuesTag(parse(`param:"side"`), "side", types.String)
		assert.NoError(t, err)
		assert.Nil(t, v)
	})
}
