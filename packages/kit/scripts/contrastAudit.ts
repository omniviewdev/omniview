import { checkColorVision, checkContrast, type ContrastTheme } from '../tokens/contrast.ts';
import { contrastPairs } from '../tokens/contrastPairs.ts';
import { THEME_DEFINITIONS } from '../tokens/themes.ts';

// Report every measurement, including non-blocking warnings and informational findings.
const reports = THEME_DEFINITIONS.map((theme) => {
  const contrast = theme.id.startsWith('high-contrast-') ? 'high' : 'normal';
  const palette: ContrastTheme = { ...theme, contrast };
  const findings = checkContrast(palette, contrastPairs);
  const simulationWarnings = checkColorVision(palette, contrastPairs);
  return { theme: theme.id, contrast, findings, simulationWarnings };
});

if (process.argv.includes('--json')) {
  console.log(JSON.stringify(reports, null, 2));
} else {
  console.table(
    reports.map(({ theme, contrast, findings, simulationWarnings }) => ({
      theme,
      contrast,
      errors: findings.filter((f) => f.level === 'error').length,
      warnings: findings.filter((f) => f.level === 'warning').length,
      info: findings.filter((f) => f.level === 'info').length,
      simulationWarnings: simulationWarnings.length,
    })),
  );
  console.log('Use --json for individual measurements and thresholds.');
}
