package router

import (
	"net/http"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/authz"

	"github.com/gin-gonic/gin"
)

// registerGroupIQRoutes mounts the group detection API. The board is readable
// by every signed-in user and narrows itself to the groups that user may use;
// configuration and manual runs are guarded by the group_iq permissions.
func registerGroupIQRoutes(apiRouter *gin.RouterGroup) {
	boardRoute := apiRouter.Group("/group-iq")
	boardRoute.Use(middleware.UserAuth())
	{
		boardRoute.GET("/board", controller.GetGroupIQBoard)
		boardRoute.GET("/board/:id/runs", controller.GetGroupIQRuns)
		boardRoute.GET("/board/:id/runs/:run_id/animation", middleware.DisableCache(), controller.GetGroupIQPelicanAnimation)
	}

	manageRoute := apiRouter.Group("/group-iq")
	manageRoute.Use(middleware.AdminAuth())
	// Static paths come before /:id so they are not matched as an id.
	for _, route := range groupIQPermissionRoutes {
		handlePermissionRoute(manageRoute, route.method, route.path, route.permission, route.handler)
	}
}

var groupIQPermissionRoutes = []permissionRoute{
	{method: http.MethodGet, path: "/options", permission: authz.GroupIQRead, handler: controller.GetGroupIQOptions},
	{method: http.MethodPost, path: "/check", permission: authz.GroupIQOperate, handler: controller.TriggerGroupIQCheck},
	{method: http.MethodPost, path: "/", permission: authz.GroupIQWrite, handler: controller.AddGroupIQTarget},
	{method: http.MethodGet, path: "/:id/runs", permission: authz.GroupIQRead, handler: controller.GetGroupIQRuns},
	{method: http.MethodPost, path: "/:id/check", permission: authz.GroupIQOperate, handler: controller.TriggerGroupIQCheck},
	{method: http.MethodPut, path: "/order", permission: authz.GroupIQWrite, handler: controller.ReorderGroupIQTargets},
	// The group is in the body, not the path: a group's name can hold any
	// character. It comes before "/:id", or "enabled" would be read as an id.
	{method: http.MethodPut, path: "/enabled", permission: authz.GroupIQWrite, handler: controller.SetGroupIQChecksEnabled},
	{method: http.MethodDelete, path: "/checks", permission: authz.GroupIQWrite, handler: controller.DeleteGroupIQChecks},
	// Before "/:id", or "checks" would be read as an id.
	{method: http.MethodPut, path: "/checks", permission: authz.GroupIQWrite, handler: controller.SaveGroupIQChecks},
	{method: http.MethodPut, path: "/:id/enabled", permission: authz.GroupIQWrite, handler: controller.SetGroupIQTargetEnabled},
	{method: http.MethodPut, path: "/:id", permission: authz.GroupIQWrite, handler: controller.UpdateGroupIQTarget},
	{method: http.MethodDelete, path: "/:id", permission: authz.GroupIQWrite, handler: controller.DeleteGroupIQTarget},
}
