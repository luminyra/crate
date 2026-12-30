package crate_test

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/luminyra/crate/event"
	crate "github.com/luminyra/crate/sdk/go"
)

func ExampleClient_Upload() {
	client, err := crate.Dial(crate.ClientConfig{Address: "crate.internal:9090", Key: "crate_sk_...", Insecure: true})
	if err != nil {
		log.Print(err)
		return
	}
	defer func() { _ = client.Close() }()
	report, err := os.Open("report.pdf")
	if err != nil {
		log.Print(err)
		return
	}
	defer func() { _ = report.Close() }()
	ctx := context.Background()
	// The size is that of the file. A large one goes in parts.
	f, err := client.Upload(ctx, crate.Upload{
		Uploader: "the-user-id", Purpose: "document", ContentType: "application/pdf", Name: "Q3 report.pdf",
	}, report)
	if err != nil {
		log.Print(err)
		return
	}
	// Give the address to whoever may read the file; keep the key.
	d, err := client.DownloadURL(ctx, f.GetKey())
	if err != nil {
		log.Print(err)
		return
	}
	log.Print("works until ", d.GetExpireTime().AsTime())
}

func ExampleClient_List() {
	client, err := crate.Dial(crate.ClientConfig{Address: "crate.internal:9090", Key: "crate_sk_...", Insecure: true})
	if err != nil {
		log.Print(err)
		return
	}
	defer func() { _ = client.Close() }()
	for f, err := range client.List(context.Background(), crate.ListOptions{Uploader: "the-user-id"}) {
		if err != nil {
			log.Print(err)
			return
		}
		log.Print(f.GetKey(), f.GetSize())
	}
}

func ExampleWebhook() {
	handler, err := crate.Webhook{
		FileDeleted: func(_ context.Context, m event.Message[event.FileDeletedData]) error {
			log.Printf("%s of %s is gone: %s", m.Data.Key, m.Data.Uploader, m.Data.Reason)
			return nil
		},
		// The app's webhook.secrets in crate's configuration.
		Secrets: []string{"whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"},
	}.Handler()
	if err != nil {
		log.Print(err)
		return
	}
	http.Handle("/hooks/crate", handler)
}
