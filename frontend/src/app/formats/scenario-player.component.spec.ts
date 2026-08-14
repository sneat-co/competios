import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { vi } from 'vitest';
import { findFormatScenario } from './format-scenarios';
import { ScenarioPlayerComponent } from './scenario-player.component';

describe('ScenarioPlayerComponent', () => {
  it('starts in the configured middle snapshot and makes controls semantic', async () => {
    await TestBed.configureTestingModule({ imports: [ScenarioPlayerComponent] }).compileComponents();
    const fixture = TestBed.createComponent(ScenarioPlayerComponent);
    fixture.componentRef.setInput('scenario', findFormatScenario('swiss')!);
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain('The last score groups create the final pairings.');
    expect(fixture.nativeElement.querySelector('[aria-label="Show previous snapshot"]')).toBeTruthy();
    expect(fixture.nativeElement.querySelector('[aria-label="Show next snapshot"]')).toBeTruthy();
  });

  it('stops at the terminal snapshot and disables Next', async () => {
    await TestBed.configureTestingModule({ imports: [ScenarioPlayerComponent] }).compileComponents();
    const fixture = TestBed.createComponent(ScenarioPlayerComponent);
    fixture.componentRef.setInput('scenario', findFormatScenario('single-elimination')!);
    fixture.detectChanges();
    fixture.componentInstance.next();
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain('A wins the final over B.');
    expect(fixture.nativeElement.querySelector('[aria-label="Show next snapshot"]')?.disabled).toBe(true);
  });

  it('Play advances deterministically to terminal state and then pauses', async () => {
    vi.useFakeTimers();
    await TestBed.configureTestingModule({ imports: [ScenarioPlayerComponent] }).compileComponents();
    const fixture = TestBed.createComponent(ScenarioPlayerComponent);
    fixture.componentRef.setInput('scenario', findFormatScenario('single-elimination')!);
    fixture.detectChanges();
    fixture.componentInstance.togglePlay();
    vi.advanceTimersByTime(5200);
    fixture.detectChanges();
    expect(fixture.componentInstance.atEnd()).toBe(true);
    expect(fixture.componentInstance.playing()).toBe(false);
    vi.useRealTimers();
  });
});
