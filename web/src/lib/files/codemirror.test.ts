import { describe, expect, test } from 'bun:test';
import { EditorState } from '@codemirror/state';
import { EditorView, keymap } from '@codemirror/view';
import { basicSetup, EditorView as SetupView } from 'codemirror';

// A dependency update can leave more than one copy of a CodeMirror package in bun.lock. Each
// copy ignores what is made with another, so the editor loses its theme, its highlighting and
// its keys, with no error. `bun update` on the package that is there twice fixes it.
describe('CodeMirror', () => {
	test('has one copy of its view package', () => {
		expect(SetupView === EditorView).toBe(true);
	});

	test('sees the keys of its own packages', () => {
		const ours = EditorState.create({ extensions: [keymap.of([])] }).facet(keymap).length;
		const all = EditorState.create({ extensions: [keymap.of([]), basicSetup] }).facet(
			keymap
		).length;
		expect(all).toBeGreaterThan(ours);
	});
});
