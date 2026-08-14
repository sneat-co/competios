import { Injectable } from '@angular/core';
import { BaseStyle } from 'primeng/base';

/**
 * PrimeNG always injects its three-rule base stylesheet, even in unstyled mode.
 * Those exact rules live in the external global stylesheet, so the CSP-safe
 * provider suppresses only that runtime `<style>` insertion.
 */
@Injectable()
export class PrimeNgExternalBaseStyle extends BaseStyle {
  override loadBaseCSS = (_options?: {}): undefined => undefined;
}
