package server

import "github.com/labstack/echo/v4"

func Start(e *echo.Echo) {
	e.POST("/login", login)
	e.DELETE("/sessions/:id", logout)
}
