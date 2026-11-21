# frp 构建与打包。
#
# 用法：
#   make                                构建当前平台的产物
#   make build                          同 make，只构建当前平台
#   make package                        构建并生成当前平台归档
#   make all                            构建全部支持平台（不生成归档）
#   make all package                    构建并打包全部支持平台
#   make PLATFORM=linux ARCH=arm_hf package
#   make init                           go mod tidy + npm install
#   make print-target                   打印解析后的变量
#   make clean                          清理当前目标
#   make distclean                      清理 build/
#
# 支持的平台组合：
#   windows/amd64
#   linux/amd64
#   linux/arm64
#   linux/arm_hf    （GOARCH=arm GOARM=7）
#   linux/arm       （GOARCH=arm GOARM=5）
#
# Windows 上 make 统一用 cmd.exe 执行命令，Linux / WSL 用 /bin/sh；
# 归档和目录复制交给 scripts/package/main.go，不依赖 zip / tar / xcopy。

.DEFAULT_GOAL := build
.NOTPARALLEL:

GO ?= go
NODE ?= node
VERSION ?=

BUILD_ROOT := build
HOST_OS := $(shell $(GO) env GOHOSTOS)
HOST_ARCH := $(shell $(GO) env GOHOSTARCH)
HOST_EXE := $(if $(filter windows,$(HOST_OS)),.exe,)
PACKAGE_TOOL := $(BUILD_ROOT)/package$(HOST_EXE)

DETECTED_ARCH := $(shell $(GO) env GOARCH)
DETECTED_GOARM := $(shell $(GO) env GOARM)
ifeq ($(DETECTED_ARCH),arm)
ifeq ($(DETECTED_GOARM),7)
DEFAULT_ARCH := arm_hf
else
DEFAULT_ARCH := arm
endif
else
DEFAULT_ARCH := $(DETECTED_ARCH)
endif

PLATFORM ?= $(HOST_OS)
ARCH ?= $(DEFAULT_ARCH)

SUPPORTED_TARGETS := windows/amd64 linux/amd64 linux/arm64 linux/arm_hf linux/arm
ALL_BUILD_STEPS := $(addprefix build-,$(subst /,-,$(SUPPORTED_TARGETS)))
ALL_PACKAGE_STEPS := $(addprefix package-,$(subst /,-,$(SUPPORTED_TARGETS)))
TARGET := $(PLATFORM)/$(ARCH)
ifeq ($(filter $(TARGET),$(SUPPORTED_TARGETS)),)
$(error 不支持的平台组合 '$(TARGET)'，可选：$(SUPPORTED_TARGETS))
endif

GOOS := $(PLATFORM)
ifeq ($(ARCH),arm_hf)
GOARCH := arm
GOARM := 7
else
ifeq ($(ARCH),arm)
GOARCH := arm
GOARM := 5
else
GOARCH := $(ARCH)
GOARM :=
endif
endif

TARGET_NAME := frp-$(PLATFORM)-$(ARCH)
OUT_DIR := $(BUILD_ROOT)/$(TARGET_NAME)
EXE_EXT := $(if $(filter windows,$(PLATFORM)),.exe,)
FRPS_BIN := $(OUT_DIR)/frps$(EXE_EXT)
FRPC_BIN := $(OUT_DIR)/frpc$(EXE_EXT)
WEBUI_DIR := $(OUT_DIR)/webui
DATA_DIR := $(OUT_DIR)/data
CONFIG_TEMPLATE := $(DATA_DIR)/config.json
ARCHIVE_FORMAT := $(if $(filter windows,$(PLATFORM)),zip,tar.gz)
ARCHIVE := $(BUILD_ROOT)/$(TARGET_NAME).$(ARCHIVE_FORMAT)
PACKAGED_WEBUI_DIST_DIR := ../webui

GIT_DESCRIBE := $(shell git describe --tags --always --dirty)
APP_VERSION := $(if $(strip $(VERSION)),$(strip $(VERSION)),$(if $(strip $(GIT_DESCRIBE)),$(strip $(GIT_DESCRIBE)),dev))
GO_LDFLAGS := -X main.version=$(APP_VERSION)

ifeq ($(HOST_OS),windows)
SHELL := cmd.exe
MKDIR = if not exist "$(subst /,\,$(1))" mkdir "$(subst /,\,$(1))"
RMDIR = if exist "$(subst /,\,$(1))" rmdir /s /q "$(subst /,\,$(1))"
RM_FILE = if exist "$(subst /,\,$(1))" del /q "$(subst /,\,$(1))"
CD := cd /D
NPM_BIN := npm.cmd
WEBUI_SRC := frps\webui
NPM_CI_IF_MISSING := if not exist node_modules $(NPM_BIN) ci
GO_ENV := set "GOOS=$(GOOS)" && set "GOARCH=$(GOARCH)" && set "GOARM=$(GOARM)" && set "CGO_ENABLED=0" &&
else
SHELL := /bin/sh
MKDIR = mkdir -p '$(1)'
RMDIR = rm -rf '$(1)'
RM_FILE = rm -f '$(1)'
CD := cd
NPM_BIN := npm
WEBUI_SRC := frps/webui
NPM_CI_IF_MISSING := if [ ! -d node_modules ]; then $(NPM_BIN) ci; fi
GO_ENV := GOOS=$(GOOS) GOARCH=$(GOARCH) GOARM=$(GOARM) CGO_ENABLED=0
endif

.PHONY: all build package create-archive init init-frps init-frpc init-webui \
        prepare build-frps build-frpc build-webui build-config webui-dist \
        clean distclean print-target $(ALL_BUILD_STEPS) $(ALL_PACKAGE_STEPS)

define TARGET_STEP_RULES
build-$(subst /,-,$(1)):
	+@$(MAKE) --no-print-directory PLATFORM=$(word 1,$(subst /, ,$(1))) ARCH=$(word 2,$(subst /, ,$(1))) SKIP_WEBUI=1 build

package-$(subst /,-,$(1)):
	+@$(MAKE) --no-print-directory PLATFORM=$(word 1,$(subst /, ,$(1))) ARCH=$(word 2,$(subst /, ,$(1))) SKIP_WEBUI=1 package
endef
$(foreach target,$(SUPPORTED_TARGETS),$(eval $(call TARGET_STEP_RULES,$(target))))

# WebUI 与平台无关：全平台构建时在父 make 里统一生成一次，子 make 只负责复制。
$(ALL_BUILD_STEPS) $(ALL_PACKAGE_STEPS): webui-dist

ifeq ($(filter all,$(MAKECMDGOALS)),all)
all: $(ALL_BUILD_STEPS)
ifneq ($(filter package,$(MAKECMDGOALS)),)
all: $(ALL_PACKAGE_STEPS)
endif
package: $(ALL_PACKAGE_STEPS)
else
all: build
package: build create-archive
endif

build: prepare build-frps build-frpc build-webui build-config

prepare:
	@echo Preparing $(OUT_DIR)
	@$(call MKDIR,$(OUT_DIR))

$(PACKAGE_TOOL): scripts/package/main.go
	@echo Building package tool
	@$(call MKDIR,$(BUILD_ROOT))
	@$(GO) build -trimpath -o "$(PACKAGE_TOOL)" scripts/package/main.go

init: init-frps init-frpc init-webui

init-frps:
	@echo Tidying frps module
	@$(CD) frps && $(GO) mod tidy

init-frpc:
	@echo Tidying frpc module
	@$(CD) frpc && $(GO) mod tidy

init-webui:
	@echo Installing webui dependencies
	@$(CD) $(WEBUI_SRC) && $(NPM_BIN) install

build-frps:
	@echo Building frps for $(TARGET)
	@$(CD) frps && $(GO_ENV) $(GO) build -trimpath -ldflags "$(GO_LDFLAGS)" -o ../$(FRPS_BIN) ./cmd/frps

build-frpc:
	@echo Building frpc for $(TARGET)
	@$(CD) frpc && $(GO_ENV) $(GO) build -trimpath -ldflags "$(GO_LDFLAGS)" -o ../$(FRPC_BIN) ./cmd/frpc

webui-dist:
	@echo Building webui
	@$(CD) $(WEBUI_SRC) && $(NPM_CI_IF_MISSING)
	@$(CD) $(WEBUI_SRC) && $(NPM_BIN) run build

ifeq ($(SKIP_WEBUI),1)
build-webui: $(PACKAGE_TOOL)
else
build-webui: webui-dist $(PACKAGE_TOOL)
endif
	@echo Copying webui
	@"$(PACKAGE_TOOL)" -mode copy -src frps/webui/dist -dst "$(WEBUI_DIR)"

build-config:
	@echo Preparing config template
	@$(call MKDIR,$(DATA_DIR))
	@$(NODE) -e "const fs=require('fs');const cfg=JSON.parse(fs.readFileSync('frps/data/config.json','utf8'));cfg.webui.dist_dir='$(PACKAGED_WEBUI_DIST_DIR)';fs.writeFileSync('$(CONFIG_TEMPLATE)',JSON.stringify(cfg,null,2)+'\n');"

create-archive: $(PACKAGE_TOOL)
	@echo Packaging $(ARCHIVE)
	@$(call RM_FILE,$(ARCHIVE))
	@"$(PACKAGE_TOOL)" -mode archive -format "$(ARCHIVE_FORMAT)" -src "$(OUT_DIR)" -out "$(ARCHIVE)"

print-target:
	@echo PLATFORM=$(PLATFORM)
	@echo ARCH=$(ARCH)
	@echo VERSION=$(APP_VERSION)
	@echo GOOS=$(GOOS)
	@echo GOARCH=$(GOARCH)
	@echo GOARM=$(GOARM)
	@echo OUT_DIR=$(OUT_DIR)
	@echo ARCHIVE=$(ARCHIVE)

clean:
	@echo Cleaning $(OUT_DIR)
	@$(call RMDIR,$(OUT_DIR))
	@$(call RM_FILE,$(ARCHIVE))

distclean:
	@echo Cleaning $(BUILD_ROOT)
	@$(call RMDIR,$(BUILD_ROOT))
