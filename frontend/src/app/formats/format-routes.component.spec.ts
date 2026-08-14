import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { describe, expect, it } from 'vitest';
import { routes } from '../app.routes';
import { FormatDetailComponent } from './format-detail.component';
import { FormatGalleryComponent } from './format-gallery.component';

describe('format explorer routes', () => {
  it('renders the availability legend and a badge for every gallery card', async () => {
    await TestBed.configureTestingModule({ providers: [provideRouter(routes)] }).compileComponents();
    const fixture = TestBed.createComponent(FormatGalleryComponent);
    fixture.detectChanges();
    const page = fixture.nativeElement as HTMLElement;
    expect(page.textContent).toContain('Competios availability');
    expect(page.querySelectorAll('.availability-badge')).toHaveLength(5);
    expect(page.textContent).toContain('On roadmap');
  });

  it('reconstructs a detail page and safely handles an unknown deep link', async () => {
    await TestBed.configureTestingModule({ providers: [provideRouter(routes)] }).compileComponents();
    const harness = await RouterTestingHarness.create();
    let component = await harness.navigateByUrl('/tournament-formats/swiss', FormatDetailComponent);
    expect(component.scenario()?.name).toBe('Swiss system');
    expect(harness.routeNativeElement?.textContent).toContain('The last score groups create the final pairings.');
    component = await harness.navigateByUrl('/tournament-formats/not-real', FormatDetailComponent);
    expect(component.scenario()).toBeUndefined();
    expect(harness.routeNativeElement?.textContent).toContain('Format not found');
  });
});
