import { describe, expect, it } from 'vitest';
import { OrganizationChartNode } from 'primeng/organizationchart';
import { configurePrimeNgOrganizationChartForCsp } from './primeng-organization-chart-csp';

describe('PrimeNG OrganizationChart CSP adapter', () => {
  it('removes the redundant inline visibility map and is idempotent', () => {
    configurePrimeNgOrganizationChartForCsp();
    const configured = OrganizationChartNode.prototype.getChildStyle;
    configurePrimeNgOrganizationChartForCsp();

    expect(OrganizationChartNode.prototype.getChildStyle).toBe(configured);
    expect(configured.call({ leaf: false } as OrganizationChartNode, { expanded: true })).toEqual({});
  });
});
