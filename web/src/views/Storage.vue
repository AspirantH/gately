<template>
  <div>
    <PageHeader :title="t('storage.title')" doc="modules/tools" :desc="t('storage.desc')" :icon="HardDrive">
      <CompactToggle v-model="compact" />
      <ListTools :gl="gl" :placeholder="t('groupSort.search')" />
      <el-button v-if="!readonly" type="primary" :icon="Plus" @click="openEditor()">{{ t('storage.addMount') }}</el-button>
    </PageHeader>

    <GroupedList :gl="gl" :error="loadError" @retry="load" :compact="compact" grid :empty-text="t('storage.empty')">
      <template #item="{ it, item: m, sorting, bind }">
        <EntityCard v-bind="bind" :class="{ active: m.key === current?.key }" :compact="compact || sorting">
          <template #lead>
            <SortCheck v-if="sorting" :gl="gl" :id="it.id" />
            <div v-else class="mt-icon"><component :is="m.type === 'local' ? Folder : m.type === 'smb' ? Server : HardDrive" :size="18" /></div>
          </template>
          <template #title>{{ m.name }}</template>
          <template v-if="m.remark" #sub>{{ m.remark }}</template>
          <template #status>
            <StatusBadge v-if="!m.enable" type="off" :text="t('common.disabled')" />
            <StatusBadge v-else-if="m.type === 'rclone' && m.rclone && m.rclone.generation && (m.rclone.appliedGeneration ?? 0) < m.rclone.generation" type="pending" :text="t('storage.rcloneApplying')" />
            <StatusBadge v-else-if="m.type === 'rclone' && m.rclone && !m.rclone.running" type="error" :text="t('storage.rcloneNotRunning')" />
            <StatusBadge v-else-if="m.readOnly" type="info" :text="t('storage.readOnly')" />
            <StatusBadge v-else type="running" :text="t('storage.readWrite')" />
          </template>
          <Field :label="m.type === 'local' || m.type === 'rclone' ? t('storage.mountPoint') : t('storage.url')" mono>{{ m.type === 'local' ? m.path : m.type === 'rclone' ? m.mountPoint : m.url }}</Field>
          <Field v-if="m.type === 'rclone'" :label="t('storage.remoteWebdav')" mono>{{ m.url }}</Field>
          <div v-if="m.type === 'rclone' && (m.rclone?.error || (m.rclone?.lastExit && m.rclone.lastExit !== '正常退出'))" class="rclone-error">
            {{ m.rclone.error || m.rclone.lastExit }}
          </div>
          <template v-if="sorting" #actions>
            <SortMoves :gl="gl" :it="it" />
          </template>
          <template v-else #actions>
            <el-switch :model-value="m.enable" :disabled="readonly" :aria-label="t('common.toggleItem', { name: m.name || '-' })" size="small" @change="(v: boolean) => toggle(m, v)" />
            <el-button text size="small" :icon="readonly ? Eye : Pencil" @click="openEditor(m)">{{ editText }}</el-button>
            <el-button v-if="!readonly" text size="small" :icon="CopyPlus" @click="openEditor(m, true)">{{ t('common.duplicate') }}</el-button>
            <el-button text size="small" :icon="ScrollText" @click="openObjectLogs(objectTarget('storage', m, { text: true }))">{{ t('logx.object.menu') }}</el-button>
            <!-- 删除前列出引用这个挂载的对象（定时备份、证书部署、使用同一目录的文件服务等），确认后才删除 -->
            <el-button v-if="!readonly" text size="small" type="danger" :icon="Trash2" @click="remove(m)">{{ t('storage.remove') }}</el-button>
            <!-- 当前正在浏览的挂载点显示「收起」，再点一次关闭目录面板 -->
            <el-button v-if="current?.key === m.key" size="small" :icon="FolderClosed" @click="closeBrowser">{{ t('common.collapse') }}</el-button>
            <el-button v-else type="primary" size="small" :icon="FolderOpen" :disabled="!m.enable" @click="browse(m)">{{ t('storage.browse') }}</el-button>
          </template>
        </EntityCard>
      </template>
    </GroupedList>

    <div v-if="current" ref="browserCard" class="g-card">
      <div class="g-card-head g-sticky-bar">
        <div class="g-card-title"><FolderOpen :size="16" />{{ current.name }}</div>
        <div class="toolbar">
          <el-button size="small" :icon="RefreshCw" @click="refresh">{{ t('common.refresh') }}</el-button>
          <template v-if="!current.readOnly && !readonly">
            <el-button size="small" :icon="FolderPlus" @click="newFolder">{{ t('storage.newFolder') }}</el-button>
            <el-button size="small" type="primary" :icon="Upload" :loading="uploading" @click="pickFiles">{{ t('common.upload') }}</el-button>
          </template>
          <input ref="fileInput" type="file" multiple hidden @change="onPicked" />
          <el-button size="small" text :icon="X" :aria-label="t('common.close')" :title="t('common.close')" @click="closeBrowser" />
        </div>
      </div>
      <div class="g-card-body">
        <el-breadcrumb separator="/" class="crumbs">
          <el-breadcrumb-item v-for="(c, i) in crumbs" :key="i">
            <a class="crumb" @click="go(c.path)">{{ c.name }}</a>
          </el-breadcrumb-item>
        </el-breadcrumb>
        <el-alert v-if="listError" type="error" :title="listError" :closable="false" show-icon />
        <!-- 目录条目多时只渲染当前页 -->
        <el-table v-else v-loading="loading" :data="filePager.rows.value" :empty-text="t('storage.emptyDir')" size="small" row-key="name">
          <el-table-column :label="t('common.name')" min-width="220">
            <template #default="{ row }">
              <a class="name" @click="open(row)">
                <component :is="row.isDir ? Folder : File" :size="15" class="ico" />{{ row.name }}
              </a>
            </template>
          </el-table-column>
          <el-table-column :label="t('storage.size')" width="110" align="right">
            <template #default="{ row }">{{ row.isDir ? '—' : fmtSize(row.size) }}</template>
          </el-table-column>
          <el-table-column :label="t('storage.modTime')" width="170" class-name="hide-sm">
            <template #default="{ row }">{{ fmtTime(row.modTime) }}</template>
          </el-table-column>
          <el-table-column :label="t('common.actions')" width="150" align="right">
            <template #default="{ row }">
              <el-button v-if="!row.isDir" text size="small" :icon="Download" :aria-label="t('common.download')" @click="download(row)" />
              <template v-if="!current.readOnly && !readonly">
                <el-button text size="small" :icon="Pencil" :aria-label="t('storage.rename')" @click="rename(row)" />
                <el-popconfirm :title="row.isDir ? t('storage.confirmDeleteDir', { name: row.name }) : t('storage.confirmDeleteFile', { name: row.name })" @confirm="del(row)">
                  <template #reference>
                    <el-button text size="small" type="danger" :icon="Trash2" :aria-label="t('common.delete')" />
                  </template>
                </el-popconfirm>
              </template>
            </template>
          </el-table-column>
        </el-table>
        <ListPager v-if="!listError" :pager="filePager" :anchor="browserCard" />
      </div>
    </div>

    <ProgramInstall base="/api/storage" :title="t('storage.rcloneInstall')" @changed="load" />
    <!-- Windows 盘符挂载依赖 WinFsp，作为系统组件单独展示安装状态 -->
    <ProgramInstall v-if="isWindows && !readonly" base="/api/storage/winfsp" :title="t('storage.winfspInstall')" @changed="load" />
    <div class="g-card rclone-bin">
      <div class="g-card-head"><div class="g-card-title"><Terminal :size="16" />{{ t('storage.rcloneBinary') }}</div></div>
      <div class="g-card-body">
        <el-form label-width="110px" :label-position="labelPosition">
          <el-form-item :label="t('storage.rcloneBinary')">
            <el-input v-model="rcloneBinary" class="mono" :placeholder="rcloneBinaryPlaceholder" />
            <div class="form-help">{{ t('storage.rcloneBinaryHelp') }}</div>
          </el-form-item>
          <el-form-item :label="t('storage.rcloneCacheDir')">
            <el-input v-model="rcloneCacheDir" class="mono" :placeholder="rcloneDefaultCacheDir" />
            <div class="form-help">{{ t('storage.rcloneCacheDirHelp') }}</div>
          </el-form-item>
        </el-form>
        <div class="rclone-bin-actions">
          <el-button type="primary" size="small" :icon="Save" @click="saveRCloneBinary">{{ t('common.save') }}</el-button>
          <el-button size="small" :icon="Upload" :loading="uploadingBinary" @click="pickRCloneBinary">{{ t('storage.rcloneUpload') }}</el-button>
          <input ref="rcloneBinaryInput" type="file" hidden @change="onRCloneBinaryPicked" />
        </div>
        <div class="form-help rclone-download">
          {{ t('storage.rcloneBinaryDownload') }}
          <a v-if="rcloneDownloadUrl" :href="rcloneDownloadUrl" target="_blank" rel="noopener noreferrer">{{ rcloneDownloadUrl }}</a>
          <a v-else href="https://rclone.org/downloads/" target="_blank" rel="noopener noreferrer">https://rclone.org/downloads/</a>
          <span v-if="rcloneDownloadUrl" class="rclone-download-meta">{{ t('storage.rcloneDownloadMeta', { version: rcloneDownloadVersion, platform: rcloneDownloadPlatform }) }}</span>
        </div>
      </div>
    </div>

    <LogCard url="/api/storage/logs" :clearable="!readonly" />

    <el-dialog v-model="editorVisible" :title="readonly ? t('viewState.viewItem') : editing.key ? t('storage.editMount') : t('storage.addMount')" width="760px" :fullscreen="isMobile" class="mount-editor-dialog" :before-close="editorGuard.beforeClose">
      <CopyHint :from="copyFrom" secrets />
      <el-form :model="editing" label-width="130px" :label-position="labelPosition" :disabled="readonly">
        <el-form-item :label="t('common.name')"><el-input v-model="editing.name" /></el-form-item>
        <GroupInput v-model="editing.group" :groups="gl.groupNames.value" />
        <el-form-item :label="t('storage.type')">
          <el-radio-group v-model="editing.type" @change="onTypeChange">
            <el-radio-button value="local">{{ t('storage.localDir') }}</el-radio-button>
            <el-radio-button value="smb">{{ t('storage.remoteSmb') }}</el-radio-button>
            <el-radio-button value="rclone">rclone</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item v-if="editing.type === 'local'" :label="t('storage.dir')">
          <el-input v-model="editing.path" class="mono" placeholder="/data/share" />
          <ConfigDirHint :paths="[editing.path]" />
        </el-form-item>
        <template v-else-if="editing.type === 'rclone'">
          <el-form-item><template #label>{{ t('storage.url') }} <FieldTip :content="t('storage.urlTip')" /></template>
            <el-input v-model="editing.url" class="mono" placeholder="https://nas.example.com:5006/dav" />
          </el-form-item>
          <el-row :gutter="12">
            <el-col :span="12">
              <el-form-item><template #label>{{ t('storage.vendor') }} <FieldTip :content="t('storage.vendorTip')" /></template>
                <el-select v-model="editing.vendor" class="w-full">
                  <el-option v-for="v in ['nextcloud', 'owncloud', 'sharepoint', 'sharepoint-ntlm', 'fastmail', 'rclone', 'other']" :key="v" :label="vendorLabel(v)" :value="v" />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item><template #label>{{ t('storage.rootPath') }} <FieldTip :content="t('storage.rootPathTip')" /></template>
                <el-input v-model="editing.rootPath" class="mono" placeholder="可选，远端子目录" />
              </el-form-item>
            </el-col>
          </el-row>
          <el-form-item><template #label>{{ t('storage.username') }} <FieldTip :content="t('storage.usernameTip')" /></template><el-input v-model="editing.username" /></el-form-item>
          <el-form-item><template #label>{{ t('storage.password') }} <FieldTip :content="t('storage.passwordTip')" /></template><SecretInput v-model="editing.password" :reveal="secretOf(secretKey && `/api/storage/mounts/${secretKey}/secrets`, 'password')" /></el-form-item>
          <el-form-item><template #label>{{ t('storage.skipVerify') }} <FieldTip :content="t('storage.skipVerifyTip')" /></template>
            <el-switch v-model="editing.skipVerify" />
            <span class="help">{{ t('storage.skipVerifyHelp') }}</span>
          </el-form-item>
          <el-form-item><template #label>{{ t('storage.mountPoint') }} <FieldTip :content="mountPointTip" /></template>
            <el-input v-model="editing.mountPoint" class="mono" :placeholder="mountPointPlaceholder" />
            <ConfigDirHint :paths="[editing.mountPoint || '']" />
          </el-form-item>

          <el-collapse v-model="rcloneOpenGroups" class="rclone-collapse" :class="{ 'rclone-collapse-top': labelPosition === 'top' }">
            <el-collapse-item name="webdav" :title="t('storage.rcloneWebdavAdvanced')">
              <el-form-item><template #label>{{ t('storage.bearerToken') }} <FieldTip :content="t('storage.bearerTokenTip')" /></template><SecretInput v-model="editing.bearerToken" class="mono" :reveal="secretOf(secretKey && `/api/storage/mounts/${secretKey}/secrets`, 'bearerToken')" /></el-form-item>
              <el-form-item><template #label>{{ t('storage.bearerTokenCommand') }} <FieldTip :content="t('storage.bearerTokenCommandTip')" /></template><SecretInput v-model="editing.bearerTokenCommand" class="mono" :reveal="secretOf(secretKey && `/api/storage/mounts/${secretKey}/secrets`, 'bearerTokenCommand')" /></el-form-item>
              <el-form-item><template #label>{{ t('storage.headers') }} <FieldTip :content="t('storage.headersTip')" /></template><SecretInput v-model="editing.headers" class="mono" placeholder="key,value,key,value" :reveal="secretOf(secretKey && `/api/storage/mounts/${secretKey}/secrets`, 'headers')" /></el-form-item>
              <el-row :gutter="12">
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.encoding') }} <FieldTip :content="t('storage.encodingTip')" /></template><el-input v-model="editing.encoding" class="mono" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.pacerMinSleep') }} <FieldTip :content="t('storage.pacerMinSleepTip')" /></template><el-input v-model="editing.pacerMinSleep" class="mono" placeholder="10ms" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.chunkSize') }} <FieldTip :content="t('storage.chunkSizeTip')" /></template><el-input v-model="editing.chunkSize" class="mono" placeholder="10485760" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.unixSocket') }} <FieldTip :content="t('storage.unixSocketTip')" /></template><el-input v-model="editing.unixSocket" class="mono" placeholder="/run/webdav.sock" /></el-form-item></el-col>
              </el-row>
            </el-collapse-item>

            <el-collapse-item name="cache" :title="t('storage.rcloneCache')">
              <el-row :gutter="12">
                <el-col :span="12">
                  <el-form-item><template #label>{{ t('storage.vfsCacheMode') }} <FieldTip :content="t('storage.vfsCacheModeTip')" /></template>
                    <el-select v-model="editing.vfsCacheMode" class="w-full">
                      <el-option v-for="mode in ['writes', 'minimal', 'full', 'off']" :key="mode" :label="mode" :value="mode" />
                    </el-select>
                  </el-form-item>
                </el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.vfsCacheMaxSize') }} <FieldTip :content="t('storage.vfsCacheMaxSizeTip')" /></template><el-input v-model="editing.vfsCacheMaxSize" class="mono" placeholder="如 4G，留空不限" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.vfsCacheMaxAge') }} <FieldTip :content="t('storage.vfsCacheMaxAgeTip')" /></template><el-input v-model="editing.vfsCacheMaxAge" class="mono" placeholder="3600s" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.vfsCacheMinFree') }} <FieldTip :content="t('storage.vfsCacheMinFreeTip')" /></template><el-input v-model="editing.vfsCacheMinFree" class="mono" placeholder="如 1G" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.dirCacheTime') }} <FieldTip :content="t('storage.dirCacheTimeTip')" /></template><el-input v-model="editing.dirCacheTime" class="mono" placeholder="100s" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.pollInterval') }} <FieldTip :content="t('storage.pollIntervalTip')" /></template><el-input v-model="editing.pollInterval" class="mono" placeholder="20s" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.readChunkSize') }} <FieldTip :content="t('storage.readChunkSizeTip')" /></template><el-input v-model="editing.readChunkSize" class="mono" placeholder="128M" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.readChunkSizeMax') }} <FieldTip :content="t('storage.readChunkSizeMaxTip')" /></template><el-input v-model="editing.readChunkSizeMax" class="mono" placeholder="off / -1" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.readChunkStreams') }} <FieldTip :content="t('storage.readChunkStreamsTip')" /></template><el-input v-model="editing.readChunkStreams" class="mono" placeholder="0" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.readAhead') }} <FieldTip :content="t('storage.readAheadTip')" /></template><el-input v-model="editing.readAhead" class="mono" placeholder="1M" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.writeWait') }} <FieldTip :content="t('storage.writeWaitTip')" /></template><el-input v-model="editing.writeWait" class="mono" placeholder="1s" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.writeBack') }} <FieldTip :content="t('storage.writeBackTip')" /></template><el-input v-model="editing.writeBack" class="mono" placeholder="5s" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.readWait') }} <FieldTip :content="t('storage.readWaitTip')" /></template><el-input v-model="editing.readWait" class="mono" placeholder="20ms" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.diskSpaceTotal') }} <FieldTip :content="t('storage.diskSpaceTotalTip')" /></template><el-input v-model="editing.diskSpaceTotal" class="mono" placeholder="-1" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.retries') }} <FieldTip :content="t('storage.retriesTip')" /></template><el-input-number v-model="editing.retries" :min="0" :max="999" class="w-full" /></el-form-item></el-col>
              </el-row>
              <el-form-item label-width="0" class="rclone-flags">
                <el-checkbox v-model="editing.vfsUsedIsSize">{{ t('storage.vfsUsedIsSize') }} <FieldTip :content="t('storage.vfsUsedIsSizeTip')" /></el-checkbox>
                <el-checkbox v-model="editing.vfsLinks">{{ t('storage.vfsLinks') }} <FieldTip :content="t('storage.vfsLinksTip')" /></el-checkbox>
              </el-form-item>
            </el-collapse-item>

            <el-collapse-item name="fuse" :title="t('storage.rcloneFuse')">
              <el-row :gutter="12">
                <el-col :span="12"><el-form-item><template #label>UID <FieldTip :content="t('storage.uidTip')" /></template><el-input v-model="editing.uid" class="mono" placeholder="0" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>GID <FieldTip :content="t('storage.gidTip')" /></template><el-input v-model="editing.gid" class="mono" placeholder="0" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.umask') }} <FieldTip :content="t('storage.umaskTip')" /></template><el-input v-model="editing.umask" class="mono" placeholder="如022" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.dirPerms') }} <FieldTip :content="t('storage.dirPermsTip')" /></template><el-input v-model="editing.dirPerms" class="mono" placeholder="0777" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.filePerms') }} <FieldTip :content="t('storage.filePermsTip')" /></template><el-input v-model="editing.filePerms" class="mono" placeholder="0666" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.linkPerms') }} <FieldTip :content="t('storage.linkPermsTip')" /></template><el-input v-model="editing.linkPerms" class="mono" placeholder="0666" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.maxReadahead') }} <FieldTip :content="t('storage.maxReadaheadTip')" /></template><el-input v-model="editing.maxReadahead" class="mono" placeholder="128K" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.devName') }} <FieldTip :content="t('storage.devNameTip')" /></template><el-input v-model="editing.devName" class="mono" :placeholder="t('storage.devNamePlaceholder')" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.volName') }} <FieldTip :content="t('storage.volNameTip')" /></template><el-input v-model="editing.volName" class="mono" :placeholder="t('storage.volNamePlaceholder')" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.attrTimeout') }} <FieldTip :content="t('storage.attrTimeoutTip')" /></template><el-input v-model="editing.attrTimeout" class="mono" placeholder="1s" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.fuseExtraOptions') }} <FieldTip :content="t('storage.fuseExtraOptionsTip')" /></template><el-input v-model="editing.fuseExtraOptions" class="mono" placeholder="如 'attr_timeout=1s,max_readahead=256k'" /></el-form-item></el-col>
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.extraFlags') }} <FieldTip :content="t('storage.extraFlagsTip')" /></template><el-input v-model="editing.extraFlags" class="mono" placeholder="如 'debug,allow_root'" /></el-form-item></el-col>
                <el-col :span="12">
                  <el-form-item><template #label>{{ t('storage.asyncRead') }} <FieldTip :content="t('storage.asyncReadTip')" /></template>
                    <el-select v-model="editing.asyncRead" class="w-full">
                      <el-option :label="t('storage.rcloneDefault')" value="" />
                      <el-option label="true" value="true" />
                      <el-option label="false" value="false" />
                    </el-select>
                  </el-form-item>
                </el-col>
              </el-row>
              <el-form-item label-width="0" class="rclone-flags">
                <el-checkbox v-model="editing.allowOther">{{ t('storage.allowOther') }} <FieldTip :content="t('storage.allowOtherTip')" /></el-checkbox>
                <el-checkbox v-model="editing.allowNonEmpty">{{ t('storage.allowNonEmpty') }} <FieldTip :content="t('storage.allowNonEmptyTip')" /></el-checkbox>
                <el-checkbox v-model="editing.allowRoot">{{ t('storage.allowRoot') }} <FieldTip :content="t('storage.allowRootTip')" /></el-checkbox>
                <el-checkbox v-model="editing.defaultPermissions">{{ t('storage.defaultPermissions') }} <FieldTip :content="t('storage.defaultPermissionsTip')" /></el-checkbox>
                <el-checkbox v-model="editing.writebackCache">{{ t('storage.writebackCache') }} <FieldTip :content="t('storage.writebackCacheTip')" /></el-checkbox>
                <el-checkbox v-model="editing.directIO">{{ t('storage.directIO') }} <FieldTip :content="t('storage.directIOTip')" /></el-checkbox>
                <el-checkbox v-model="editing.caseInsensitive">{{ t('storage.caseInsensitive') }} <FieldTip :content="t('storage.caseInsensitiveTip')" /></el-checkbox>
                <el-checkbox v-model="editing.debugFUSE">{{ t('storage.debugFUSE') }} <FieldTip :content="t('storage.debugFUSETip')" /></el-checkbox>
              </el-form-item>
            </el-collapse-item>

            <el-collapse-item name="other" :title="t('storage.rcloneOther')">
              <el-row :gutter="12">
                <el-col :span="12"><el-form-item><template #label>{{ t('storage.timeout') }} <FieldTip :content="t('storage.timeoutTip')" /></template><el-input v-model="editing.timeout" class="mono" placeholder="1m" /></el-form-item></el-col>
              </el-row>
              <el-form-item label-width="0" class="rclone-flags">
                <el-checkbox v-model="editing.noChecksum">{{ t('storage.noChecksum') }} <FieldTip :content="t('storage.noChecksumTip')" /></el-checkbox>
                <el-checkbox v-model="editing.noSeek">{{ t('storage.noSeek') }} <FieldTip :content="t('storage.noSeekTip')" /></el-checkbox>
                <el-checkbox v-model="editing.noModTime">{{ t('storage.noModTime') }} <FieldTip :content="t('storage.noModTimeTip')" /></el-checkbox>
              </el-form-item>
              <el-form-item><template #label>{{ t('storage.extraArgs') }} <FieldTip :content="t('storage.extraArgsTip')" /></template>
                <el-input v-model="editing.extraArgs" class="mono" placeholder="--bwlimit 1M --no-traverse" />
                <div class="form-help">{{ t('storage.extraArgsHelp') }}</div>
              </el-form-item>
            </el-collapse-item>
          </el-collapse>
          <el-alert v-if="editing.rclone?.error" type="error" :title="editing.rclone.error" :closable="false" show-icon />
          <el-alert v-if="editing.rclone?.lastExit && editing.rclone.lastExit !== '正常退出'" type="warning" :title="editing.rclone.lastExit" :closable="false" show-icon />
        </template>
        <template v-else>
          <el-form-item :label="t('storage.url')">
            <el-input v-model="editing.url" class="mono" placeholder="smb://192.168.1.10/share" />
            <div v-if="editing.type === 'smb'" class="form-help">{{ t('storage.smbUrlHelp') }}</div>
          </el-form-item>
          <el-form-item :label="t('storage.username')"><el-input v-model="editing.username" /></el-form-item>
          <el-form-item :label="t('storage.password')"><SecretInput v-model="editing.password" :reveal="secretOf(secretKey && `/api/storage/mounts/${secretKey}/secrets`, 'password')" /></el-form-item>
          <el-form-item v-if="editing.type === 'smb'" :label="t('storage.domain')">
            <el-input v-model="editing.domain" placeholder="WORKGROUP" />
            <div class="form-help">{{ t('storage.domainHelp') }}</div>
          </el-form-item>
          <el-form-item v-else :label="t('storage.skipVerify')">
            <el-switch v-model="editing.skipVerify" />
            <span class="help">{{ t('storage.skipVerifyHelp') }}</span>
          </el-form-item>
        </template>
        <el-form-item :label="t('storage.readOnlyLabel')"><el-switch v-model="editing.readOnly" /></el-form-item>
        <el-form-item :label="t('common.enable')"><el-switch v-model="editing.enable" /></el-form-item>
        <el-form-item :label="t('common.remark')"><el-input v-model="editing.remark" /></el-form-item>
      </el-form>
      <template #footer>
        <EditFooter :saving="saving" @cancel="editorGuard.close()" @save="save" />
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { useI18n } from 'vue-i18n'
import { CopyPlus, Download, Eye, File, Folder, FolderClosed, FolderOpen, FolderPlus, HardDrive, Pencil, Plus, RefreshCw, Save, ScrollText, Server, Terminal, Trash2, Upload, X } from 'lucide-vue-next'
import { objectTarget, openObjectLogs } from '../objectLogs'
import { api, errorText, type SystemInfo } from '../api'
import LogCard from '../components/LogCard.vue'
import SecretInput from '../components/SecretInput.vue'
import ConfigDirHint from '../components/ConfigDirHint.vue'
import FieldTip from '../components/FieldTip.vue'
import { secretOf } from '../secrets'
import PageHeader from '../components/PageHeader.vue'
import ListPager from '../components/ListPager.vue'
import { usePager } from '../composables/usePager'
import EntityCard from '../components/EntityCard.vue'
import GroupedList from '../components/GroupedList.vue'
import GroupInput from '../components/GroupInput.vue'
import ListTools from '../components/ListTools.vue'
import SortCheck from '../components/SortCheck.vue'
import SortMoves from '../components/SortMoves.vue'
import { useGroupedList } from '../composables/useGroupSort'
import CompactToggle from '../components/CompactToggle.vue'
import { useCompactView } from '../composables/useCompactView'
import Field from '../components/Field.vue'
import StatusBadge from '../components/StatusBadge.vue'
import CopyHint from '../components/CopyHint.vue'
import ProgramInstall from '../components/ProgramInstall.vue'
import { createItem, uniqueName, type CopySource } from '../copyDraft'
import { useFormLayout } from '../composables/useIsMobile'
import EditFooter from '../components/EditFooter.vue'
import { useEditGuard } from '../composables/useEditGuard'
import { isReadonly as readonly } from '../nav'
import { confirmImpact } from '../composables/useImpactConfirm'

interface Mount {
  key?: string
  name: string
  // group 为列表中的分组名称，只影响展示，留空为未分组
  group?: string
  type: 'local' | 'smb' | 'rclone'
  remark: string
  enable: boolean
  readOnly: boolean
  path: string
  url: string
  username: string
  password: string
  skipVerify: boolean
  // SMB 认证所用的域或工作组，仅 smb 类型使用
  domain?: string
  // rclone 挂载点与 mount 选项
  mountPoint?: string
  vendor?: string
  rootPath?: string
  bearerToken?: string
  bearerTokenCommand?: string
  encoding?: string
  headers?: string
  pacerMinSleep?: string
  chunkSize?: string
  unixSocket?: string
  vfsCacheMode?: string
  vfsCacheMaxSize?: string
  vfsCacheMaxAge?: string
  vfsCacheMinFree?: string
  dirCacheTime?: string
  pollInterval?: string
  readChunkSize?: string
  readChunkSizeMax?: string
  readChunkStreams?: string
  readAhead?: string
  writeWait?: string
  writeBack?: string
  readWait?: string
  diskSpaceTotal?: string
  vfsUsedIsSize?: boolean
  vfsLinks?: boolean
  uid?: string
  gid?: string
  umask?: string
  dirPerms?: string
  filePerms?: string
  linkPerms?: string
  allowOther?: boolean
  allowNonEmpty?: boolean
  allowRoot?: boolean
  defaultPermissions?: boolean
  writebackCache?: boolean
  directIO?: boolean
  asyncRead?: string
  debugFUSE?: boolean
  caseInsensitive?: boolean
  maxReadahead?: string
  volName?: string
  devName?: string
  fuseExtraOptions?: string
  extraFlags?: string
  timeout?: string
  attrTimeout?: string
  retries?: number
  noChecksum?: boolean
  noSeek?: boolean
  noModTime?: boolean
  extraArgs?: string
  rclone?: { running: boolean; pid?: number; restarts: number; error?: string; lastExit?: string; generation?: number; appliedGeneration?: number }
}
interface Entry {
  name: string
  isDir: boolean
  size: number
  modTime: string
}

const { t } = useI18n()
// 列表最近一次加载失败的原因，空为成功；接口出错时列表显示错误而不是空状态
const loadError = ref('')
const { isMobile, labelPosition } = useFormLayout()
const mounts = ref<Mount[]>([])
const compact = useCompactView('storage')
// 挂载列表的搜索、分组与排序
const gl = useGroupedList<Mount>({
  storageKey: 'storage.groups',
  items: () => mounts.value,
  base: '/api/storage/mounts',
  reload: load,
  matches: (m, q) => [m.name, m.group ?? '', m.remark, m.path, m.url, m.mountPoint ?? ''].join('\n').toLowerCase().includes(q),
})
// rclone 可执行文件路径与缓存根目录（全局配置，所有 rclone 挂载共用）
const rcloneBinary = ref('')
const rcloneCacheDir = ref('')
const rcloneDefaultCacheDir = ref('')
const rcloneBinaryInput = ref<HTMLInputElement>()
const uploadingBinary = ref(false)
// 适配当前平台的最新版 rclone 下载直链（由后端按 GitHub Releases latest 解析）
const rcloneDownloadUrl = ref('')
const rcloneDownloadVersion = ref('')
const rcloneDownloadPlatform = ref('')
// 服务端平台决定路径示例：Windows 用盘符，Linux/OpenWrt 用斜杠路径；只做提示，不预填
const systemOs = ref('')
const isWindows = computed(() => systemOs.value === 'windows')
const mountPointExample = computed(() => isWindows.value ? 'X:\\' : '/x')
const mountPointPlaceholder = computed(() => `如 ${mountPointExample.value}`)
const mountPointTip = computed(() => t('storage.mountPointTip', { example: mountPointExample.value }))
const rcloneBinaryPlaceholder = computed(() => isWindows.value ? '如 C:\\gately\\data\\bin\\rclone.exe' : '/usr/bin/rclone')
// 编辑框中默认展开的高级分组
const rcloneOpenGroups = ref<string[]>(['cache'])
const editorVisible = ref(false)
const editing = ref<Mount>(empty())
const saving = ref(false)
// 编辑弹窗的未保存保护；只读查看时不拦截关闭
const editorGuard = useEditGuard({ visible: editorVisible, value: () => editing.value, disabled: () => readonly.value })
const editText = computed(() => (readonly.value ? t('viewState.view') : t('common.edit')))
// 复制条目时的模板，普通新增与编辑时为 null
const copyFrom = ref<CopySource | null>(null)
// 查看密钥明文时取自哪个条目：复制时为模板，提交占位符即沿用模板的密钥
const secretKey = computed(() => editing.value.key || copyFrom.value?.key)

const current = ref<Mount>()
const cwd = ref('/')
const entries = ref<Entry[]>([])
const loading = ref(false)
const listError = ref('')
const uploading = ref(false)
const fileInput = ref<HTMLInputElement>()
// 目录列表分页：进入其他目录或切换挂载时回到第 1 页，刷新、上传与删除后保持当前页
const filePager = usePager(() => entries.value, { storageKey: 'storage.files', resetOn: [cwd, () => current.value?.key] })
const browserCard = ref<HTMLElement | null>(null)

// 厂商显示名：rclone 内部值多为小写，按 Lucky 的预制名称展示
const vendorNames: Record<string, string> = {
  nextcloud: 'Nextcloud', owncloud: 'Owncloud', sharepoint: 'SharePoint',
  'sharepoint-ntlm': 'SharePoint-NTLM', fastmail: 'Fastmail',
  rclone: 'Rclone WebDAV', other: 'Other',
}
function vendorLabel(v: string) { return vendorNames[v] ?? v }

// rclone 挂载的默认值，参考 Lucky wanji 的 rclone 配置
function rcloneDefaults() {
  return {
    mountPoint: '',
    vendor: 'other',
    rootPath: '',
    bearerToken: '',
    bearerTokenCommand: '',
    encoding: '',
    headers: '',
    pacerMinSleep: '',
    chunkSize: '',
    unixSocket: '',
    vfsCacheMode: 'writes',
    vfsCacheMaxSize: '-1',
    vfsCacheMaxAge: '3600s',
    vfsCacheMinFree: '-1',
    dirCacheTime: '300s',
    pollInterval: '60s',
    readChunkSize: '128M',
    readChunkSizeMax: '-1',
    readChunkStreams: '0',
    readAhead: '1M',
    writeWait: '1s',
    writeBack: '5s',
    readWait: '20ms',
    diskSpaceTotal: '-1',
    vfsUsedIsSize: false,
    vfsLinks: false,
    uid: '0',
    gid: '0',
    umask: '',
    dirPerms: '0777',
    filePerms: '0666',
    linkPerms: '0666',
    allowOther: false,
    allowNonEmpty: false,
    allowRoot: false,
    defaultPermissions: false,
    writebackCache: false,
    directIO: false,
    asyncRead: '',
    debugFUSE: false,
    caseInsensitive: false,
    maxReadahead: '128K',
    devName: '',
    volName: '',
    fuseExtraOptions: '',
    extraFlags: '',
    timeout: '1m',
    attrTimeout: '1s',
    retries: 3,
    noChecksum: false,
    noSeek: false,
    noModTime: false,
    extraArgs: '',
  }
}

function applyRCloneDefaults(m: Mount) {
  const d = rcloneDefaults() as Partial<Mount>
  for (const [k, v] of Object.entries(d)) {
    const cur = (m as unknown as Record<string, unknown>)[k]
    // 只补未设置的字段，保留用户显式填的 0 / false
    if (cur === undefined || cur === '') (m as unknown as Record<string, unknown>)[k] = v
  }
}

function onTypeChange() {
  if (editing.value.type === 'rclone') applyRCloneDefaults(editing.value)
}

function empty(): Mount {
  return {
    name: '', type: 'local', remark: '', enable: true, readOnly: false,
    path: '', url: '', username: '', password: '', skipVerify: false, domain: '',
    ...rcloneDefaults(),
  }
}

const crumbs = computed(() => {
  const out = [{ name: t('storage.root'), path: '/' }]
  let acc = ''
  for (const seg of cwd.value.split('/').filter(Boolean)) {
    acc += '/' + seg
    out.push({ name: seg, path: acc })
  }
  return out
})

function join(dir: string, name: string): string {
  return (dir === '/' ? '' : dir) + '/' + name
}

function fmtSize(n: number): string {
  if (n < 1024) {
    return `${n} B`
  }
  const units = ['KB', 'MB', 'GB', 'TB']
  let v = n / 1024
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(v >= 100 ? 0 : 1)} ${units[i]}`
}

function fmtTime(s: string): string {
  const d = new Date(s)
  return isNaN(d.getTime()) || d.getFullYear() < 1980 ? '—' : d.toLocaleString()
}

async function load() {
  try {
    mounts.value = await api.get('/api/storage/mounts')
    if (current.value) {
      current.value = mounts.value.find((m) => m.key === current.value?.key)
    }
    loadError.value = ''
  } catch (e) {
    loadError.value = errorText(e)
  }
}

// 查询适配当前 CPU 架构/系统的最新版 rclone 直链；失败时保留官网下载页兜底
async function loadRCloneDownloadUrl() {
  try {
    const [dl, status] = await Promise.all([
      api.get<{ url: string; version: string; error?: string }>('/api/storage/rclone/download-url'),
      api.get<{ os: string; arch: string }>('/api/status'),
    ])
    rcloneDownloadUrl.value = dl.url ?? ''
    rcloneDownloadVersion.value = dl.version ?? ''
    rcloneDownloadPlatform.value = status ? `${status.os}/${status.arch}` : ''
  } catch {
    rcloneDownloadUrl.value = ''
    rcloneDownloadVersion.value = ''
  }
}

async function loadSystemInfo() {
  try {
    const v = await api.get<SystemInfo>('/api/system/info')
    systemOs.value = v.os ?? ''
  } catch {
    systemOs.value = ''
  }
}

async function loadRCloneBinary() {
  try {
    const v = await api.get<{ binary: string; cacheDir: string; defaultCacheDir: string }>('/api/storage/rclone')
    rcloneBinary.value = v.binary ?? ''
    rcloneCacheDir.value = v.cacheDir ?? ''
    rcloneDefaultCacheDir.value = v.defaultCacheDir ?? ''
  } catch {
    // 模块未启用或无权访问时保持为空
  }
}

async function saveRCloneBinary() {
  try {
    await api.put('/api/storage/rclone', { binary: rcloneBinary.value, cacheDir: rcloneCacheDir.value })
    ElMessage.success(t('common.saved'))
    await load()
  } catch (e) {
    ElMessage.error((e as Error).message)
  }
}

function pickRCloneBinary() {
  rcloneBinaryInput.value?.click()
}

// 上传官网下载的二进制到配置目录 bin/rclone，并清空自定义路径使其立即生效
async function onRCloneBinaryPicked(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  uploadingBinary.value = true
  try {
    const fd = new FormData()
    fd.append('file', file, file.name)
    const v = await api.post<{ binary: string }>('/api/storage/rclone/upload', fd)
    rcloneBinary.value = ''
    ElMessage.success(t('storage.rcloneUploaded', { path: v.binary }))
    await load()
    await loadRCloneBinary()
  } catch (e) {
    ElMessage.error((e as Error).message)
  } finally {
    uploadingBinary.value = false
  }
}

// openEditor 打开编辑框：copy 为 true 时以 m 为模板新建副本
function openEditor(m?: Mount, copy = false) {
  editing.value = m ? JSON.parse(JSON.stringify(m)) : empty()
  copyFrom.value = null
  if (m && copy) {
    copyFrom.value = { key: m.key ?? '', name: m.name }
    editing.value.key = ''
    editing.value.name = uniqueName(m.name, mounts.value.map((x) => x.name))
  }
  editorVisible.value = true
}

async function save() {
  saving.value = true
  try {
    const { key } = editing.value
    const type = editing.value.type
    const enable = editing.value.enable
    const body = { ...editing.value }
    delete body.key
    // rclone 运行状态由后端生成，不随配置提交
    delete body.rclone
    let savedKey = key
    if (key) {
      await api.put(`/api/storage/mounts/${key}`, body)
    } else {
      const created = await createItem<{ key?: string }>('/api/storage/mounts', body, copyFrom.value)
      savedKey = created?.key
    }
    editorVisible.value = false
    await refreshMountState(savedKey, type, enable)
  } catch (e) {
    ElMessage.error((e as Error).message)
  } finally {
    saving.value = false
  }
}

// crud 的变更回调在持锁状态下只登记期望代次，真正的启停由后端异步完成。
// 前端轮询到“已应用代次 >= 提交时代次”且运行态符合预期，才认为本次保存/启停完成。
async function waitMountState(key: string, wantRunning: boolean) {
  const deadline = Date.now() + 5000
  let generation: number | undefined
  let errorStreak = 0
  while (Date.now() < deadline) {
    await load()
    const m = mounts.value.find((item) => item.key === key)
    if (!m || m.type !== 'rclone') return
    if (generation === undefined) generation = m.rclone?.generation
    const generationReady = generation === undefined || (m.rclone?.appliedGeneration ?? 0) >= generation
    if (generationReady && m.rclone?.running === wantRunning) return
    // 已应用本次配置后仍报告错误，才当作本次失败；旧错误不再干扰
    errorStreak = wantRunning && generationReady && m.rclone?.error ? errorStreak + 1 : 0
    if (errorStreak >= 2) return
    await new Promise((resolve) => window.setTimeout(resolve, 250))
  }
  await load()
}

async function refreshMountState(key?: string, type?: Mount['type'], enable?: boolean) {
  if (key && type === 'rclone' && enable !== undefined) {
    await waitMountState(key, enable)
  } else {
    await load()
  }
}

async function toggle(m: Mount, enable: boolean) {
  // 停用前列出受影响的引用；没有引用时直接停用
  if (!enable && !(await confirmImpact({ kind: 'storage', key: m.key ?? '', name: m.name, action: 'disable' }))) {
    return
  }
  try {
    await api.put(`/api/storage/mounts/${m.key}/enable`, { enable })
    if (!enable && current.value?.key === m.key) {
      current.value = undefined
    }
    await refreshMountState(m.key, m.type, enable)
  } catch (e) {
    ElMessage.error((e as Error).message)
  }
}

async function remove(m: Mount) {
  if (!(await confirmImpact({ kind: 'storage', key: m.key ?? '', name: m.name, action: 'delete', message: t('storage.confirmRemove') }))) {
    return
  }
  try {
    await api.del(`/api/storage/mounts/${m.key}`)
    if (current.value?.key === m.key) {
      current.value = undefined
    }
    await load()
  } catch (e) {
    ElMessage.error((e as Error).message)
  }
}

function browse(m: Mount) {
  current.value = m
  go('/')
}

// closeBrowser 收起目录面板，只清空浏览状态，不改挂载点本身
function closeBrowser() {
  current.value = undefined
  cwd.value = '/'
  entries.value = []
  listError.value = ''
}

async function go(p: string) {
  if (!current.value) {
    return
  }
  loading.value = true
  listError.value = ''
  try {
    const r = await api.get<{ path: string; entries: Entry[] | null }>(`/api/storage/files/${current.value.key}/list?path=${encodeURIComponent(p)}`)
    cwd.value = r.path
    entries.value = r.entries ?? []
  } catch (e) {
    listError.value = (e as Error).message
    entries.value = []
  } finally {
    loading.value = false
  }
}

const refresh = () => go(cwd.value)

function open(e: Entry) {
  if (e.isDir) {
    go(join(cwd.value, e.name))
  } else {
    download(e)
  }
}

function download(e: Entry) {
  // 浏览器携带会话 Cookie 直接下载，不经过内存
  const a = document.createElement('a')
  a.href = `/api/storage/files/${current.value?.key}/download?path=${encodeURIComponent(join(cwd.value, e.name))}`
  a.download = e.name
  a.click()
}

function pickFiles() {
  fileInput.value?.click()
}

async function onPicked() {
  const input = fileInput.value
  if (!input?.files?.length || !current.value) {
    return
  }
  uploading.value = true
  try {
    // 逐个文件上传，并携带大小供远程 WebDAV 使用
    for (const f of Array.from(input.files)) {
      const fd = new FormData()
      fd.append('file', f, f.name)
      await api.post(`/api/storage/files/${current.value.key}/upload?path=${encodeURIComponent(cwd.value)}&size=${f.size}`, fd)
    }
    ElMessage.success(t('storage.uploadDone'))
  } catch (e) {
    ElMessage.error((e as Error).message)
  } finally {
    input.value = ''
    uploading.value = false
    await refresh()
  }
}

async function newFolder() {
  try {
    const { value } = await ElMessageBox.prompt(t('storage.folderName'), t('storage.newFolder'), { inputPattern: /^[^/\\]+$/, inputErrorMessage: t('storage.nameInvalid') })
    await api.post(`/api/storage/files/${current.value?.key}/mkdir`, { path: join(cwd.value, value) })
    await refresh()
  } catch (e) {
    if (e !== 'cancel') {
      ElMessage.error((e as Error).message)
    }
  }
}

async function rename(e: Entry) {
  try {
    const { value } = await ElMessageBox.prompt(t('storage.newName'), t('storage.rename'), { inputValue: e.name, inputPattern: /^[^/\\]+$/, inputErrorMessage: t('storage.nameInvalid') })
    await api.post(`/api/storage/files/${current.value?.key}/rename`, { from: join(cwd.value, e.name), to: join(cwd.value, value) })
    await refresh()
  } catch (err) {
    if (err !== 'cancel') {
      ElMessage.error((err as Error).message)
    }
  }
}

async function del(e: Entry) {
  try {
    await api.del(`/api/storage/files/${current.value?.key}?path=${encodeURIComponent(join(cwd.value, e.name))}`)
    await refresh()
  } catch (err) {
    ElMessage.error((err as Error).message)
  }
}

let statusTimer: number | undefined

onMounted(() => {
  void load()
  void loadSystemInfo()
  void loadRCloneBinary()
  void loadRCloneDownloadUrl()
  // rclone 进程可能自动重启或异常退出，页面停留期间持续校准状态
  statusTimer = window.setInterval(() => {
    if (!document.hidden) void load()
  }, 5000)
})

onBeforeUnmount(() => {
  if (statusTimer !== undefined) {
    window.clearInterval(statusTimer)
  }
})
</script>

<style scoped>
/* 空状态占满整行网格，才能在页面中水平居中 */
.toolbar {
  display: flex;
  gap: var(--g-space-3);
  flex-wrap: wrap;
}
.crumbs {
  margin-bottom: var(--g-space-5);
}
.crumb,
.name {
  cursor: pointer;
}
.name {
  display: inline-flex;
  align-items: center;
  gap: var(--g-space-2);
}
.name:hover,
.crumb:hover {
  color: var(--g-text-primary);
}
.ico {
  flex: none;
  color: var(--el-text-color-secondary);
}
.mt-icon {
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: var(--g-radius);
  background: var(--el-fill-color);
  color: var(--g-text-primary);
}
.active {
  outline: 2px solid var(--el-color-primary);
  outline-offset: -2px;
}
.rclone-error {
  margin-top: var(--g-space-2);
  font-size: var(--g-fs-sm);
  line-height: 1.5;
  color: var(--el-color-danger);
  word-break: break-all;
}
.rclone-options {
  width: 100%;
  row-gap: var(--g-space-3);
}
.rclone-collapse {
  width: 100%;
  margin-bottom: var(--g-space-5);
}
.rclone-collapse :deep(.el-collapse-item__content) {
  padding-bottom: var(--g-space-5);
}
/* 高级参数标签较长：加宽标签列避免换行，输入框相应收窄，两列仍保持对齐 */
.rclone-collapse:not(.rclone-collapse-top) :deep(.el-form-item:not(.rclone-flags) > .el-form-item__label) {
  flex: 0 0 170px !important;
  width: 170px !important;
}
/* 无标签的复选框行与右侧输入区对齐，不再贴着弹窗左边 */
.rclone-collapse:not(.rclone-collapse-top) :deep(.rclone-flags) {
  margin-left: 170px;
}
/* 固定列宽网格，避免不同文案长度导致多行复选框错位 */
.rclone-flags {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--g-space-1) var(--g-space-5);
}
.rclone-flags :deep(.el-checkbox) {
  margin-right: 0;
  min-width: 0;
}
@media (max-width: 900px) {
  .rclone-flags {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .rclone-collapse:not(.rclone-collapse-top) :deep(.rclone-flags) {
    margin-left: 0;
  }
}
.w-full {
  width: 100%;
}
.rclone-bin {
  margin-top: var(--g-space-6);
}
.rclone-bin-actions {
  display: flex;
  gap: var(--g-space-3);
  flex-wrap: wrap;
  align-items: center;
  margin-top: var(--g-space-4);
}
.rclone-download {
  margin-top: var(--g-space-3);
  word-break: break-all;
}
.rclone-download a {
  color: var(--el-color-primary);
}
.rclone-download-meta {
  display: block;
  margin-top: var(--g-space-0);
  opacity: 0.8;
}
@media (max-width: 767.98px) {
  .rclone-options :deep(.el-col),
  .rclone-collapse :deep(.el-col) {
    width: 100%;
    max-width: 100%;
  }
  :deep(.hide-sm) {
    display: none;
  }
}
</style>
