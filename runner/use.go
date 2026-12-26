package runner

import (
	"context"
	"fmt"
	"maps"

	"github.com/kydyrmyshev/iexpect-go/jsonpath"
	"github.com/kydyrmyshev/iexpect-go/spec"
	"github.com/kydyrmyshev/iexpect-go/vars"
)

type fileExecution struct {
	r                   *Runner
	res                 *FileResult
	evaluatedCommonVars map[string]any
	deferredCleanups    []func(context.Context)
}

func (fr *fileExecution) runSteps(ctx context.Context, vc *vars.Context, f *spec.File, prefix string, deferAlwaysSteps bool) (captured map[string]bool, ok bool) {
	captured = map[string]bool{}
	ok = true
	for i := range f.Steps {
		step := &f.Steps[i]
		if deferAlwaysSteps && step.Always {
			continue
		}
		name := prefix + stepName(step, i)
		if !ok && !step.Always {
			fr.add(name, StepResult{Method: stepMethod(step), Skipped: true})
			continue
		}
		names, passed := fr.runOne(ctx, vc, step, name)
		if !passed {
			ok = false
			continue
		}
		maps.Copy(captured, names)
	}

	if deferAlwaysSteps {
		fr.deferredCleanups = append(fr.deferredCleanups, func(ctx context.Context) {
			fr.runAlwaysSteps(ctx, vc, f, prefix)
		})
	}
	return captured, ok
}

func (fr *fileExecution) runAlwaysSteps(ctx context.Context, vc *vars.Context, f *spec.File, prefix string) {
	for i := range f.Steps {
		if step := &f.Steps[i]; step.Always {
			fr.runOne(ctx, vc, step, prefix+stepName(step, i))
		}
	}
}

func (fr *fileExecution) runDeferredCleanups(ctx context.Context) {
	for len(fr.deferredCleanups) > 0 {
		last := len(fr.deferredCleanups) - 1
		cleanup := fr.deferredCleanups[last]
		fr.deferredCleanups = fr.deferredCleanups[:last]
		cleanup(ctx)
	}
}

func (fr *fileExecution) runOne(ctx context.Context, vc *vars.Context, step *spec.Step, name string) (map[string]bool, bool) {
	if step.Use != "" {
		return fr.runUse(ctx, vc, step, name)
	}
	sr := fr.r.runWithRetry(ctx, vc, step)
	fr.add(name, sr)
	captured := map[string]bool{}
	for k := range step.Capture {
		captured[k] = true
	}
	return captured, sr.Passed()
}

func (fr *fileExecution) runUse(ctx context.Context, vc *vars.Context, step *spec.Step, name string) (map[string]bool, bool) {
	sr := StepResult{Method: "USE", URL: step.Use}
	f := step.Used
	if f == nil {
		sr.fail("use: file is not loaded (use spec.Load)")
		fr.add(name, sr)
		return nil, false
	}

	child, err := fr.isolatedContextForUsedFile(vc, step)
	if err != nil {
		sr.fail("%v", err)
		fr.add(name, sr)
		return nil, false
	}

	captured, ok := fr.runSteps(ctx, child, f, name+" › ", true)
	if !ok {
		return nil, false
	}

	if step.Capture == nil {
		for k := range captured {
			vc.Set(k, child.Vars[k])
		}
		return captured, true
	}

	names := map[string]bool{}
	for _, k := range sortedStrKeys(step.Capture) {
		v, found := jsonpath.Get(child.Vars, step.Capture[k])
		if !found {
			sr.fail("capture %s: %q not found in variables of %s", k, step.Capture[k], f.Path)
			continue
		}
		vc.Set(k, v)
		names[k] = true
	}
	if len(sr.Errors) > 0 {
		fr.add(name, sr)
		return nil, false
	}
	return names, true
}

func (fr *fileExecution) isolatedContextForUsedFile(vc *vars.Context, step *spec.Step) (*vars.Context, error) {
	child := vars.New(vc.Gens, vc.Rand)
	child.Env = vc.Env
	child.Set("run", map[string]any{
		"id":   fr.r.opts.RunID,
		"seed": float64(fr.r.opts.Seed),
	})

	unevaluated := map[string]any{}
	for k, v := range fr.r.opts.Vars {
		if _, ready := fr.evaluatedCommonVars[k]; !ready {
			unevaluated[k] = v
		}
	}
	maps.Copy(unevaluated, step.Used.Vars)
	for k, v := range fr.evaluatedCommonVars {
		if _, overridden := unevaluated[k]; !overridden {
			child.Set(k, v)
		}
	}
	for _, k := range sortedKeys(step.With) {
		v, err := vc.Interpolate(step.With[k])
		if err != nil {
			return nil, fmt.Errorf("with.%s: %w", k, err)
		}
		child.Set(k, v)
		delete(unevaluated, k)
	}
	if err := child.Define(unevaluated); err != nil {
		return nil, err
	}
	return child, nil
}

func (fr *fileExecution) add(name string, sr StepResult) {
	sr.Name = name
	fr.res.Steps = append(fr.res.Steps, sr)
}

func stepName(step *spec.Step, i int) string {
	switch {
	case step.Name != "":
		return step.Name
	case step.Used != nil && step.Used.Name != "":
		return step.Used.Name
	default:
		return fmt.Sprintf("step %d", i+1)
	}
}

func stepMethod(step *spec.Step) string {
	switch {
	case step.Use != "":
		return "USE"
	case step.Exec != nil:
		return "EXEC"
	case step.SQL != nil:
		return "SQL"
	default:
		return step.Request.Method
	}
}
