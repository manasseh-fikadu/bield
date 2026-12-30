package cli

import "slices"

func init() {
	commands = slices.Concat(
		basicCommands(),
		deviceCommands(),
		agentCommands(),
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
		inferenceCommands(),
		adminCommands(),
		tokenCommands(),
		cloudCommands(),
		completionCommands(),
		mcpCommands(),
	)
}
