package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	root := flag.String("root", ".", "repository root")
	flag.Parse()

	files, issues, err := checkRepo(*root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doclinks: %v\n", err)
		os.Exit(2)
	}
	for _, issue := range issues {
		fmt.Fprintln(os.Stderr, issue.Error())
	}
	if len(issues) > 0 {
		fmt.Fprintf(os.Stderr, "doclinks: 检查 %d 个文件，发现 %d 个问题\n", files, len(issues))
		os.Exit(1)
	}
	fmt.Printf("doclinks: 检查 %d 个文件，通过\n", files)
}
