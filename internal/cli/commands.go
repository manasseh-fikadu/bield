package cli

import "slices"

func init() {
	commands = slices.Concat(
		basicCommands(),
		deviceCommands(),
		relayCommands(),
		alertCommands(),
		eventCommands(),
		checkCommands(),
		dockerCommands(),
		controlCommands(),
		diskCommands(),
		fileCommands(),
		editorCommands(),
		desktopCommands(),
		aiCommands(),
		threadCommands(),
		adminCommands(),
		tokenCommands(),
		completionCommands(),
		mcpCommands(),
	)
}
