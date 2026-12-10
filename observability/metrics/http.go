package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// PromHandler serves this registry in Prometheus text or OpenMetrics format based on Accept negotiation.
func (r *Registry) PromHandler() http.Handler {
	return promhttp.HandlerFor(r.Registry, promhttp.HandlerOpts{EnableOpenMetrics: true})
}
