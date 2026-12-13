package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"backend/internal/types"
)

type VietfulClient struct {
	config     types.VietfulConfig
	httpClient *http.Client

	mutex  sync.Mutex
	token  string
	expiry time.Time
}

func NewVietfulClient(config types.VietfulConfig) *VietfulClient {
	return &VietfulClient{config: config, httpClient: &http.Client{Timeout: 30 * time.Second}}
}

func (client *VietfulClient) ListProducts(ctx context.Context, productQuery types.VietfulProductQuery) ([]types.VietfulProduct, error) {
	query := url.Values{}
	query.Set("PageIndex", strconv.Itoa(productQuery.PageIndex))
	query.Set("PageSize", strconv.Itoa(productQuery.PageSize))
	if !productQuery.UpdatedAfter.IsZero() {
		query.Set("UpdatedAfter", productQuery.UpdatedAfter.UTC().Format(time.RFC3339Nano))
	}
	if productQuery.AfterProductID > 0 {
		query.Set("AfterProductId", strconv.Itoa(productQuery.AfterProductID))
	}
	endpoint := strings.TrimRight(client.config.BaseURL, "/") + "/api/v1/Products?" + query.Encode()

	var items []types.VietfulProduct
	if err := client.getJSON(ctx, endpoint, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (client *VietfulClient) getJSON(ctx context.Context, endpoint string, output any) error {
	for attempt := 0; attempt < 2; attempt++ {
		token, err := client.accessToken(ctx)
		if err != nil {
			return err
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", "Bearer "+token)

		response, err := client.httpClient.Do(request)
		if err != nil {
			return err
		}
		if response.StatusCode == http.StatusUnauthorized && attempt == 0 {
			response.Body.Close()
			client.resetToken()
			continue
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(response.Body, 512))
			return fmt.Errorf("GET %s: status %d: %s", endpoint, response.StatusCode, body)
		}
		return json.NewDecoder(response.Body).Decode(output)
	}
	return fmt.Errorf("GET %s: unauthorized", endpoint)
}

func (client *VietfulClient) accessToken(ctx context.Context) (string, error) {
	client.mutex.Lock()
	defer client.mutex.Unlock()
	if client.token != "" && time.Now().Before(client.expiry) {
		return client.token, nil
	}

	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", client.config.ClientID)
	form.Set("client_secret", client.config.ClientSecret)
	endpoint := strings.TrimRight(client.config.AuthURL, "/") + "/auth/realms/" + client.config.Realm + "/protocol/openid-connect/token"

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := client.httpClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("get token: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return "", fmt.Errorf("get token: status %d: %s", response.StatusCode, body)
	}

	var tokenResponse struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(response.Body).Decode(&tokenResponse); err != nil {
		return "", fmt.Errorf("get token: %w", err)
	}
	if tokenResponse.AccessToken == "" {
		return "", fmt.Errorf("get token: empty access_token")
	}
	client.token = tokenResponse.AccessToken
	client.expiry = time.Now().Add(time.Duration(tokenResponse.ExpiresIn)*time.Second - 30*time.Second)
	return client.token, nil
}

func (client *VietfulClient) resetToken() {
	client.mutex.Lock()
	client.token = ""
	client.mutex.Unlock()
}
