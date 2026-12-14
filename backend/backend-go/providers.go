package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

var errChatNotConfigured = errors.New("chat provider credential is not configured")

type providers struct {
	http                                       *http.Client
	chatURL, chatKey, chatModel                string
	embeddingURL, embeddingKey, embeddingModel string
	qdrantURL, qdrantKey                       string
}

func (p providers) post(ctx context.Context, endpoint, key, header string, body, result any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		if header == "Authorization" {
			key = "Bearer " + key
		}
		req.Header.Set(header, key)
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("provider returned HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(result)
}

func (p providers) Chat(ctx context.Context, messages []message) (string, error) {
	if p.chatKey == "" {
		return "", errChatNotConfigured
	}
	var resp struct{ Choices []struct{ Message message } }
	err := p.post(ctx, strings.TrimRight(p.chatURL, "/")+"/chat/completions", p.chatKey, "Authorization",
		object{"model": p.chatModel, "messages": messages, "temperature": 0.3}, &resp)
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("chat provider returned no choices")
	}
	return strings.TrimSpace(resp.Choices[0].Message.Content), nil
}

type retriever interface {
	Names(context.Context, string, string, string) ([]string, error)
}

func (p providers) Names(ctx context.Context, hotel, query, kind string) ([]string, error) {
	if p.embeddingKey == "" {
		return nil, fmt.Errorf("embedding provider credential is not configured")
	}
	var embedding struct {
		Data []struct{ Embedding []float32 }
	}
	if err := p.post(ctx, strings.TrimRight(p.embeddingURL, "/")+"/embeddings", p.embeddingKey, "Authorization",
		object{"model": p.embeddingModel, "input": query}, &embedding); err != nil {
		return nil, err
	}
	if len(embedding.Data) == 0 || len(embedding.Data[0].Embedding) == 0 {
		return nil, fmt.Errorf("embedding provider returned no vector")
	}
	var hits struct {
		Result struct {
			Points []struct{ Payload struct{ Name string } }
		}
	}
	filter := object{"must": []object{{"key": "hotel_id", "match": object{"value": hotel}}, {"key": "doc_type", "match": object{"value": kind}}}}
	err := p.post(ctx, strings.TrimRight(p.qdrantURL, "/")+"/collections/"+url.PathEscape(hotel+"_knowledge")+"/points/query",
		p.qdrantKey, "api-key", object{"query": embedding.Data[0].Embedding, "filter": filter, "limit": 8, "with_payload": true}, &hits)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, point := range hits.Result.Points {
		if name := point.Payload.Name; name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}
