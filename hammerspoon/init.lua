-- Hammerspoon 設定檔
-- 位置: dotfiles-macos/hammerspoon/init.lua → symlink 到 ~/.hammerspoon/init.lua
--
-- 雙擊 CMD 召喚 quick terminal 已移除：改由 Ghostty 自己的 global:ctrl+grave_accent
-- 處理（見 ghostty/config）。

-- 讓 AeroSpace 管得到 Discord。Discord 0.0.424 起，/Applications/Discord.app 只是
-- 啟動器，它開出來的 ~/Library/Application Support/discord/app-<版本>/Discord.app
-- 在 LaunchServices 沒有登記 pid，AeroSpace 看不到它，S 工作區的規則就不會觸發。
-- 用 open 直接開裡面那個 app 才會登記 pid，所以 Discord 啟動後若 AeroSpace 一直
-- 沒列出它，就關掉再直接開正在跑的那個版本的 app。版本路徑從程序路徑取得：
-- Hammerspoon 沒有權限列出別的 app 的 Application Support（macOS app 資料保護）。
local AEROSPACE_BIN = "/opt/homebrew/bin/aerospace"
local DISCORD_BUNDLE_ID = "com.hnc.Discord"
local DISCORD_SETTLE_SECONDS = 8 -- 啟動後給 AeroSpace 發現 Discord 的時間
local DISCORD_QUIT_TIMEOUT_SECONDS = 20
local DISCORD_RELAUNCH_COOLDOWN_SECONDS = 60 -- 直接開也失敗時，不要一直重開

local discordLastRelaunch = 0
local discordCheckTimer = nil
local discordQuitTimer = nil

local function discordRunning()
	local _, ok = hs.execute("/usr/bin/pgrep -x Discord")
	return ok == true
end

-- 啟動器開出來、正在跑的 app-<版本>/Discord.app 路徑；只有啟動器本身時是 nil
local function runningVersionedDiscordApp()
	local pids = hs.execute("/usr/bin/pgrep -x Discord") or ""
	for pid in pids:gmatch("%d+") do
		local executable = hs.execute("/bin/ps -p " .. pid .. " -o comm=") or ""
		local appPath = executable:match("^(.*/discord/app%-[%d%.]+/Discord%.app)/Contents/MacOS/Discord%s*$")
		if appPath then
			return appPath
		end
	end
	return nil
end

local function aerospaceSeesDiscord()
	local output, ok = hs.execute(AEROSPACE_BIN .. " list-apps --format '%{app-bundle-id}'")
	if not ok or not output then
		return true -- AeroSpace 沒在跑時不要動 Discord
	end
	for line in output:gmatch("[^\n]+") do
		if line == DISCORD_BUNDLE_ID then
			return true
		end
	end
	return false
end

local function relaunchDiscordDirectly()
	local appPath = runningVersionedDiscordApp()
	if not appPath then
		print("discord: no running app-*/Discord.app, leaving Discord as it is")
		return
	end
	discordLastRelaunch = hs.timer.secondsSinceEpoch()
	print("discord: AeroSpace cannot see Discord, relaunching " .. appPath)
	hs.execute("/usr/bin/osascript -e 'tell application id \"" .. DISCORD_BUNDLE_ID .. "\" to quit'")
	local waited = 0
	if discordQuitTimer then
		discordQuitTimer:stop()
	end
	discordQuitTimer = hs.timer.doEvery(0.5, function()
		waited = waited + 0.5
		if not discordRunning() then
			discordQuitTimer:stop()
			hs.task.new("/usr/bin/open", nil, { appPath }):start()
		elseif waited >= DISCORD_QUIT_TIMEOUT_SECONDS then
			discordQuitTimer:stop()
			print("discord: Discord did not quit within " .. DISCORD_QUIT_TIMEOUT_SECONDS .. "s, leaving it")
		end
	end)
end

local function ensureDiscordManaged()
	if not discordRunning() or aerospaceSeesDiscord() then
		return
	end
	if hs.timer.secondsSinceEpoch() - discordLastRelaunch < DISCORD_RELAUNCH_COOLDOWN_SECONDS then
		print("discord: still unmanaged after a direct launch, not retrying yet")
		return
	end
	relaunchDiscordDirectly()
end

local function scheduleDiscordCheck()
	if discordCheckTimer then
		discordCheckTimer:stop()
	end
	discordCheckTimer = hs.timer.doAfter(DISCORD_SETTLE_SECONDS, ensureDiscordManaged)
end

discordAppWatcher = hs.application.watcher.new(function(appName, eventType)
	if appName == "Discord" and eventType == hs.application.watcher.launched then
		scheduleDiscordCheck()
	end
end)
discordAppWatcher:start()
scheduleDiscordCheck() -- Discord 可能比 Hammerspoon 先開

-- 上面的 Discord 修正要在登入時就生效
hs.autoLaunch(true)

-- CMD+1~9 多視窗切換器停用：改用 herdr 管 tab/workspace，Ghostty 只剩一個
-- NSWindow 可切，tab 切換改用 herdr 原生的 Ctrl+B prefix。留著沒啟用是因為
-- 如果哪天放棄 herdr、要走回多視窗模式，這段邏輯還能直接復用。
--[[
local GHOSTTY_BUNDLE_ID = "com.mitchellh.ghostty"

local function focusGhosttyWindowByIndex(index)
	local output, ok =
		hs.execute(AEROSPACE_BIN .. " list-windows --monitor all --app-bundle-id " .. GHOSTTY_BUNDLE_ID .. " --json")
	if not ok or not output then
		return
	end
	local windows = hs.json.decode(output)
	if not windows or #windows == 0 then
		return
	end
	table.sort(windows, function(a, b)
		return a["window-id"] < b["window-id"]
	end)
	local target = (index == 9) and windows[#windows] or windows[index]
	if not target then
		return
	end
	hs.execute(AEROSPACE_BIN .. " focus --window-id " .. target["window-id"])
end

ghosttyNumberHotkeys = {}
for i = 1, 9 do
	ghosttyNumberHotkeys[i] = hs.hotkey.new({ "cmd" }, tostring(i), function()
		focusGhosttyWindowByIndex(i)
	end)
end

ghosttyAppWatcher = hs.application.watcher.new(function(_, eventType, app)
	if eventType ~= hs.application.watcher.activated then
		return
	end
	local isGhostty = app and app:bundleID() == GHOSTTY_BUNDLE_ID
	for _, hotkey in ipairs(ghosttyNumberHotkeys) do
		if isGhostty then
			hotkey:enable()
		else
			hotkey:disable()
		end
	end
end)
ghosttyAppWatcher:start()
--]]
