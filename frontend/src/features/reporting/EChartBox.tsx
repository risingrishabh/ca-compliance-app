import { useEffect, useRef } from 'react';
import * as echarts from 'echarts';
import type { ReportChartSpec } from '@/api/reporting';
import { formatINR } from '@/lib/format';

export function EChartBox({ chart }: { chart: ReportChartSpec }) {
  const containerRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    const instance = echarts.init(el);
    const isMoney = chart.value_unit === 'money_paise';

    instance.setOption({
      tooltip: {
        trigger: 'axis',
        valueFormatter: (val: unknown) => {
          const n = Number(val ?? 0);
          return isMoney ? formatINR(n) : String(n);
        },
      },
      legend: { bottom: 0 },
      grid: { left: 64, right: 24, top: 36, bottom: 44 },
      xAxis: {
        type: 'category',
        data: chart.categories,
        axisLabel: { fontSize: 11, color: '#475569' },
      },
      yAxis: {
        type: 'value',
        axisLabel: {
          fontSize: 11,
          color: '#475569',
          formatter: (val: number) => (isMoney ? `₹${(val / 100).toLocaleString('en-IN')}` : `${val}`),
        },
      },
      color: ['#4338ca', '#059669', '#d97706', '#dc2626'],
      series: chart.series.map((s) => ({
        name: s.name,
        type: s.type,
        data: s.data,
        smooth: s.type === 'line',
        barMaxWidth: 38,
      })),
    });

    const ro = new ResizeObserver(() => instance.resize());
    ro.observe(el);

    return () => {
      ro.disconnect();
      instance.dispose();
    };
  }, [chart]);

  return <div ref={containerRef} className="h-72 w-full" />;
}
