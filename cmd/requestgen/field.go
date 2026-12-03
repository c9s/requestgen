package main

import (
	"go/ast"
	"go/types"
	"strconv"
	"strings"

	"github.com/fatih/structtag"
	"github.com/sirupsen/logrus"
)

type Field struct {
	ReceiverName string

	Name string

	// IsSlug is used in the url as a template placeholder (the field name will be the placeholder ID).
	IsSlug bool

	// IsQuery means the parameter is sent in the URL query string.
	IsQuery bool

	Type types.Type

	// ArgType is the argument type of the setter
	ArgType     types.Type
	ArgElemType types.Type

	DocComment *ast.CommentGroup

	ArgKind types.BasicKind

	IsString bool

	IsInt bool

	IsTime bool

	IsPointer bool

	DefaultValuer string

	Default interface{}

	IsMillisecondsTime, IsSecondsTime bool

	TimeFormat string

	SetterName, AdderName string

	// JsonKey is the key that is used for setting the parameters
	JsonKey string

	// Optional - is this field an optional parameter?
	Optional bool

	// Required means we will check the interval value of the field, empty string or zero will be rejected
	Required bool

	File *ast.File

	ValidValues interface{}

	// IsSlice indicates whether the field is a slice type
	IsSlice bool
}

func parseDefaultTag(tags *structtag.Tags, fieldName string, argKind types.BasicKind) (interface{}, error) {
	defaultTag, _ := tags.Get("default")
	if defaultTag == nil {
		return nil, nil
	}

	var defaultValue interface{}
	var defaultValueStr = defaultTag.Value()

	logrus.Debugf("%s found default value: %v", fieldName, defaultValueStr)

	switch argKind {
	case types.Int, types.Int64, types.Int32:
		i, err := strconv.Atoi(defaultValueStr)
		if err != nil {
			return nil, err
		}
		defaultValue = i

	case types.String:
		defaultValue = defaultValueStr

	}

	return defaultValue, nil
}

func parseValidValuesTag(tags *structtag.Tags, fieldName string, argKind types.BasicKind) (interface{}, error) {
	validValuesTag, _ := tags.Get("validValues")
	if validValuesTag == nil {
		return nil, nil
	}

	var validValues interface{}
	validValueList := strings.Split(validValuesTag.Value(), ",")

	logrus.Debugf("%s found valid values: %v", fieldName, validValueList)

	switch argKind {
	case types.Int, types.Int64, types.Int32, types.Uint, types.Uint32, types.Uint64:
		var slice []int
		for _, s := range validValueList {
			i, err := strconv.Atoi(s)
			if err != nil {
				return nil, err
			}

			slice = append(slice, i)
		}
		validValues = slice

	case types.String:
		validValues = validValueList

	}

	return validValues, nil
}
