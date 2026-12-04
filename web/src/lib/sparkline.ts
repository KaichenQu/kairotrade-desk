import type { SparkPoint } from './api';

export const SPARK_WIDTH = 64;
export const SPARK_HEIGHT = 24;
export const SPARK_PADDING = 1;

export function validBaseline(baseline?: number | null): baseline is number {
  return baseline != null && Number.isFinite(baseline) && baseline > 0;
}

function sparkRange(data: SparkPoint[], baseline?: number | null) {
  const values = data.map(point => point.v);
  if (validBaseline(baseline)) values.push(baseline);
  const min = Math.min(...values);
  return { min, span: Math.max(...values) - min };
}

function sparkY(v: number, min: number, span: number, height: number) {
  return span ? height - SPARK_PADDING - ((v - min) / span) * (height - 2 * SPARK_PADDING) : height / 2;
}

export function sparkBaselineY(data: SparkPoint[], baseline: number, height = SPARK_HEIGHT): number {
  const { min, span } = sparkRange(data, baseline);
  return sparkY(baseline, min, span, height);
}

export function sparkPoints(data: SparkPoint[], slotCount = Math.max(data.length, ...data.map(point => point.i + 1)),
  width = SPARK_WIDTH, height = SPARK_HEIGHT, baseline?: number | null): string {
  if (data.length < 2) return '';
  const { min, span } = sparkRange(data, baseline);
  return data.map(point =>
    `${SPARK_PADDING + (point.i / (slotCount - 1)) * (width - 2 * SPARK_PADDING)},${sparkY(point.v, min, span, height)}`,
  ).join(' ');
}
