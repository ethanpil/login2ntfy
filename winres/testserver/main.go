// Test stand-in ntfy server. Listens on :18080, prints requests, returns 200.
package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Printf("%s %s\n", r.Method, r.URL.Path)
		for k, v := range r.Header {
			if k == "Title" || k == "Priority" || k == "Tags" || k == "Authorization" || k == "User-Agent" {
				fmt.Printf("  %s: %v\n", k, v)
			}
		}
		fmt.Printf("  body: %q\n", b)
		w.WriteHeader(200)
		w.Write([]byte("ok"))
	})
	log.Println("test ntfy listening on :18080")
	log.Fatal(http.ListenAndServe(":18080", nil))
}
