package otel

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/exemplar"
	"go.opentelemetry.io/otel/sdk/resource"
)

func InitMeterProvider(ctx context.Context, res *resource.Resource) (func(context.Context) error, ExporterStatus, error) {
	status := MetricExporterStatus()
	if status != ExporterStatusEnabled {
		otel.SetMeterProvider(metricnoop.NewMeterProvider())
		return nil, status, nil
	}

	metricExporter, err := otlpmetricgrpc.New(ctx)
	if err != nil {
		return nil, status, err
	}

	mp := newMeterProvider(res, sdkmetric.NewPeriodicReader(metricExporter))
	otel.SetMeterProvider(mp)

	return mp.Shutdown, status, nil
}

func newMeterProvider(res *resource.Resource, reader sdkmetric.Reader) *sdkmetric.MeterProvider {
	// otelhttp records the destination even on failed workspace validation.
	// Exemplars would otherwise retain the labels filtered out of the series.
	clientMetrics := sdkmetric.NewView(sdkmetric.Instrument{Name: "http.client.*"}, sdkmetric.Stream{
		AttributeFilter: attribute.NewDenyKeysFilter("server.address", "server.port"),
		ExemplarReservoirProviderSelector: func(sdkmetric.Aggregation) exemplar.ReservoirProvider {
			return exemplar.FixedSizeReservoirProvider(0)
		},
	})
	return sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(reader), sdkmetric.WithView(clientMetrics))
}
