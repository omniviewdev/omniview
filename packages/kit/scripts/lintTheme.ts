import {
  compileThemeVariant,
  getBuiltinDefinition,
  type CompileThemeFamily,
  type EffectiveThemeDefinition,
} from '../src/theme/compiler.ts';
import type { ContrastFinding } from '../tokens/contrast.ts';

type LintRequest = {
  readonly owner?: string;
  readonly families?: ReadonlyArray<{ readonly file: string; readonly family: CompileThemeFamily }>;
  readonly builtins?: readonly string[];
  readonly includeVariants?: boolean;
};

type LintFinding = {
  readonly file: string;
  readonly variant: string;
  readonly severity: 'error' | 'warning' | 'info';
  readonly role?: string;
  readonly rule: string;
  readonly message: string;
};

type CompiledVariant = {
  readonly file: string;
  readonly family: string;
  readonly id: string;
  readonly definition: EffectiveThemeDefinition;
};

/** Author tools embed this pure entry to run the kit compiler without a kit install or checkout. */
export function compileThemeRequest({
  owner,
  families = [],
  builtins = [],
  includeVariants,
}: LintRequest) {
  const findings: LintFinding[] = [];
  const variants: CompiledVariant[] = [];
  for (const id of builtins) {
    const definition = getBuiltinDefinition(id);
    if (definition) {
      variants.push({ file: '', family: '', id, definition });
    }
  }

  for (const { file, family } of families) {
    for (const { id: variant } of family.variants) {
      const collectContrast = ({ id, level, foreground, message }: ContrastFinding) => {
        findings.push({ file, variant, severity: level, role: foreground, rule: id, message });
      };

      const result = compileThemeVariant(family, variant, { owner: owner ?? '' });
      if (result.ok) {
        if (includeVariants) {
          variants.push({ file, family: family.id, id: variant, definition: result.definition });
        }
      } else {
        for (const error of result.errors) {
          if (error.code === 'contrast_failed') {
            collectContrast(error.finding);
          } else {
            findings.push({
              file,
              variant,
              severity: 'error',
              rule: error.code,
              message: error.message,
              ...('role' in error && error.role !== undefined && { role: error.role }),
            });
          }
        }
      }

      for (const finding of result.report.warnings) {
        collectContrast(finding);
      }

      for (const finding of result.report.info) {
        collectContrast(finding);
      }
    }
  }

  return { findings, variants };
}
