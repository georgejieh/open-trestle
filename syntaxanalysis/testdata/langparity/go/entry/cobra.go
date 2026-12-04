package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var serveCmd = &cobra.Command{
	Use:   "serve [port]",
	Short: "Start the server",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Println("serving")
	},
}

var rootCmd = &cobra.Command{Use: name}

var name = "tool"
