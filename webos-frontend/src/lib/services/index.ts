export { fsService, type FsReadOptions, type FsReadResult, type FsWriteOptions } from './fsService'
export { terminalService } from './terminalService'
export { dockerService } from './dockerService'
export { taskService } from './taskService'
export { exec } from './execService'
export { appStoreService } from './appStoreService'
import './notifyService' // side-effect: registers system_notify handler
