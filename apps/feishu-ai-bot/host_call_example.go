package main

// Example usage of unified host call API
// These functions demonstrate how to use the new JSON-based host capabilities

// Example: Read a file via HTTP API (/api/fs/:node_id/download with API token)
// File byte-stream I/O uses HTTP GET /api/fs/:node_id/download (with Range support)
// and HTTP PUT /api/fs/:node_id/raw rather than JSON-RPC WS calls.

// Example: List directory
func exampleListDir() {
	hostCallAsync("fs.list", map[string]interface{}{
		"nodeId": "local",
		"path":   "/data",
	}, func(success bool, data interface{}, err string) {
		if !success {
			logMsg("List dir failed: " + err)
			return
		}
		logMsg("Directory listing received")
	})
}

// Example: Execute shell command
func exampleExecCommand() {
	hostCallAsync("process.exec", map[string]interface{}{
		"command": "docker ps",
		"timeout": 30,
	}, func(success bool, data interface{}, err string) {
		if !success {
			logMsg("Exec failed: " + err)
			return
		}
		logMsg("Command executed successfully")
	})
}

// Example: Get system info
func exampleSystemInfo() {
	hostCallAsync("system.info", map[string]interface{}{}, func(success bool, data interface{}, err string) {
		if !success {
			logMsg("Get system info failed: " + err)
			return
		}
		logMsg("System info received")
	})
}

// Example: Get environment variable
func exampleGetEnv() {
	hostCallAsync("system.env", map[string]interface{}{
		"key": "HOME",
	}, func(success bool, data interface{}, err string) {
		if !success {
			logMsg("Get env failed: " + err)
			return
		}
		logMsg("Environment variable received")
	})
}
