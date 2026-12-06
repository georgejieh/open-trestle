package api

import "github.com/gin-gonic/gin"

func Register(r *gin.Engine) {
	r.GET("/ping", ping)
	r.Any("/proxy/*path", proxy)
	r.GET(base+"/status", ping)
}
