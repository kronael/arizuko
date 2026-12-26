package resources

import (
	"net/http"
	"reflect"

	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/settings"
)

type DaemonSettingInput struct {
	Value *string `json:"value"`
}

func init() {
	const service = "/v1/" + DaemonSettingsName + "/{service}"
	const key = service + "/{key}"
	resreg.Register(resreg.Resource{
		Name:        DaemonSettingsName,
		RequestType: reflect.TypeFor[DaemonSettingInput](),
		Endpoints: []resreg.Endpoint{
			{Verb: http.MethodGet, Path: service, Action: resreg.ActionList},
			{Verb: http.MethodGet, Path: key, Action: resreg.ActionGet},
			{Verb: http.MethodPut, Path: key, Action: resreg.ActionUpdate, Status: http.StatusNoContent},
			{Verb: http.MethodDelete, Path: key, Action: resreg.ActionDelete, Status: http.StatusNoContent},
		},
		Responses: map[resreg.Action]reflect.Type{
			resreg.ActionList: reflect.TypeFor[[]settings.View](),
			resreg.ActionGet:  reflect.TypeFor[settings.View](),
		},
	})
}
