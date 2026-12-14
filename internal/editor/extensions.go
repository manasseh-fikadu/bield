package editor

// NodeExtensions are the extensions VS Code comes with that have a version
// for the browser in their package.json, which code-server leaves out of its
// builds, so they only run on the machine. They're those of the release
// Bield installs, which testWindowsEditor checks.
var NodeExtensions = []string{
	"vscode.configuration-editing",
	"vscode.css-language-features",
	"vscode.emmet",
	"vscode.extension-editing",
	"vscode.git-base",
	"vscode.github-authentication",
	"vscode.html-language-features",
	"vscode.ipynb",
	"vscode.json-language-features",
	"vscode.markdown-language-features",
	"vscode.markdown-math",
	"vscode.merge-conflict",
	"vscode.mermaid-markdown-features",
	"vscode.npm",
	"vscode.references-view",
	"vscode.search-result",
	"vscode.simple-browser",
	"vscode.typescript-language-features",
}
