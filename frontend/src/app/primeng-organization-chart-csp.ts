import { OrganizationChartNode } from 'primeng/organizationchart';

const cspSafeChildStyle = (): Record<never, never> => ({});

/**
 * PrimeNG 21.1.9 binds row visibility through NgStyle even when the chart is
 * non-collapsible. That emits inline style attributes forbidden by the site's
 * CSP. Every educational knockout node is expanded, so the adapter removes
 * only that redundant visibility binding while retaining OrganizationChart's
 * table, connectors, classes, and semantic fallback alongside it.
 */
export function configurePrimeNgOrganizationChartForCsp(): void {
  if (Object.is(OrganizationChartNode.prototype.getChildStyle, cspSafeChildStyle)) return;
  Object.defineProperty(OrganizationChartNode.prototype, 'getChildStyle', {
    configurable: true,
    value: cspSafeChildStyle,
    writable: true,
  });
}
