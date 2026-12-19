# 磁盘维护

本机部署可设置 `LOOPFORGE_RETAIN_OUTPUTS=1`，把 `LOOPFORGE_RUN_OUTPUT_DIR` 设为与 `workspaces` 同一数据目录下的独立绝对路径。需要支持硬链接。仅在独立本地运行成功并取得空闲工作区保存租约时处理。远程执行机、共用工作区、等待审批、失败和取消的任务不执行清帧。

工作区回收前，平台把普通文件硬链接到按运行 ID 隔离的产物目录。跳过隐藏目录与隐藏文件、符号链接、私有凭据、node_modules 和部分安装缓存。运行报告使用原来的项目权限读取归档。没有定期删除归档的规则。硬链接可防止删除工作区时丢失文件，原地改写和磁盘故障仍会影响归档，重要资料需要另外备份。

渲染项目需在 delivery.sha256 和 render/media.sha256 中提供 delivery.zip、render/review.mp4、render/master.mov 的 SHA-256。确认当前交付物全部通过校验并再次核实租约后，清除 build/full 和 build/clean 下以 4 至 8 位数字命名的 .rgb，以及 build/test3.rgb 和 build/test48.rgb。已登记的产物不清理。工作区仍超过快照上限时保留原目录，稍后再次尝试。

宿主机每 5 分钟运行 scripts/storage-maintenance.py，环境变量 LOOPFORGE_DATA_DIR 指向平台数据目录，STATE_DIRECTORY 指向可写的独立状态目录。脚本原子更新 loop-outputs/.disk-status.json。使用率达到 85% 时写入系统警告，管理页面提示平台管理员。仅在此实例有对应锁文件、能取得独占锁并且没有容器引用时，回收连续 3 天闲置的执行镜像缓存，预警期间缩短为 1 天。Docker 默认构建器的悬空缓存按 7 天或预警时 1 天回收。脚本不删除数据卷、数据库文件或正式发布镜像。

MySQL 的日志保留期由数据库单独管理。缩短保留期之前应确认备份、复制和时间点恢复需求。
