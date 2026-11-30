package httperror

import (
	"errors"
	"server_nesting_optimizer/pkg/apperror"

	"github.com/gofiber/fiber/v3"
)

func writeInternalError(
	c fiber.Ctx,
) error {
	return c.Status(fiber.StatusInternalServerError).JSON(NewErrorResponse(
		string(apperror.AppCodeInternal),
		"internal server error",
		nil,
	))
}

func Handle(
	c fiber.Ctx,
	err error,
) error {
	if errors.Is(err, fiber.ErrRequestEntityTooLarge) {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(NewErrorResponse(string(apperror.AppCodeValidation), "request body is too large", nil))
	}
	if errors.Is(err, fiber.ErrNotFound) {
		return c.Status(fiber.StatusNotFound).JSON(NewErrorResponse(string(apperror.AppCodeNotFound), "route not found", nil))
	}
	appError, ok := apperror.As(err)
	if !ok {
		return writeInternalError(c)
	}

	if appError.Code == apperror.AppCodeInternal {
		return writeInternalError(c)
	}

	status := fiber.StatusInternalServerError

	switch appError.Code {
	case apperror.AppCodeResultExpired:
		status = fiber.StatusGone
	case apperror.AppCodeValidation:
		status = fiber.StatusBadRequest
	case apperror.AppCodeUnauthorized:
		status = fiber.StatusUnauthorized
	case apperror.AppCodeForbidden:
		status = fiber.StatusForbidden
	case apperror.AppCodeNotFound:
		status = fiber.StatusNotFound
	case apperror.AppCodeTimeout:
		status = fiber.StatusRequestTimeout
	case apperror.AppCodeOverloaded, apperror.AppCodePending:
		status = fiber.StatusServiceUnavailable
	case apperror.AppCodeConflict, apperror.AppCodeStale, apperror.AppCodeCancelled, apperror.AppCodeInterrupted:
		status = fiber.StatusConflict
	}

	if status == fiber.StatusInternalServerError {
		return writeInternalError(c)
	}

	return c.Status(status).JSON(NewErrorResponse(
		string(appError.Code),
		appError.Message,
		appError.Details,
	))
}
