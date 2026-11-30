package httperror

import (
	"encoding/json"
	"github.com/gofiber/fiber/v3"
	"net/http/httptest"
	"server_nesting_optimizer/pkg/apperror"
	"testing"
)

func TestResultExpiredMapping(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: Handle})
	app.Get("/expired", func(fiber.Ctx) error {
		return &apperror.AppError{Code: apperror.AppCodeResultExpired, Message: "technical result expired"}
	})
	response, err := app.Test(httptest.NewRequest("GET", "/expired", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err = json.NewDecoder(response.Body).Decode(&body); err != nil || response.StatusCode != 410 || body.Error.Code != "nesting_result_expired" {
		t.Fatal(response.StatusCode, body, err)
	}
}
