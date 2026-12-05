//go:build no_storage && !no_backup

package registry

// 配置备份的挂载目的地由存储挂载模块实现：使用 no_storage 构建时必须同时带上 no_backup。
// 这是编译期实现依赖，不影响运行时开关；存储挂载模块可以在管理界面中关闭，
// 关闭后备份到挂载点会失败，邮件目的地仍可用。
// 这里引用一个不存在的标识符，让错误的组合在编译期失败，报错信息直接说明原因。
var _ = backupModuleRequiresStorageModule_addNoBackupTag
