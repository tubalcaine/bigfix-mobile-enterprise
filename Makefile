# BigFix Enterprise Mobile (BEM) Server - Build System
#
# Targets:
#   make build          - Build for current platform
#   make release        - Build for all platforms (Linux, macOS, Windows)
#   make packages       - Create release archives (tar.gz and zip)
#   make installers     - Create .deb, .rpm and Windows installer packages
#   make clean          - Remove build artifacts
#   make test           - Run tests
#   make version        - Display version information

# Version information
VERSION := $(shell cat VERSION)
BUILD_DATE := $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")

# Binary name
BINARY_NAME := bem
PACKAGE_NAME := bigfix-mobile-enterprise

# Build directory
BUILD_DIR := build
DIST_DIR := dist

# Archive tool: macOS ships BSD tar, Linux ships GNU tar, and they use
# different options to rename files inside an archive. TAR_RENAME is followed
# directly by the quoted /old/new/ pattern, with no space.
UNAME_S := $(shell uname -s)
ifeq ($(UNAME_S),Darwin)
# Use the system tar explicitly, in case GNU tar is first in PATH. The extra
# settings keep macOS metadata (._ files, xattrs) out of the archives.
TAR := COPYFILE_DISABLE=1 /usr/bin/tar --no-xattrs
TAR_RENAME := -s
else
TAR := tar
TAR_RENAME := --transform=s
endif

# Builds the .deb and .rpm packages: https://nfpm.goreleaser.com
NFPM := nfpm

# Go build flags
LDFLAGS := -ldflags "-X main.Version=$(VERSION) -X main.BuildDate=$(BUILD_DATE) -X main.GitCommit=$(GIT_COMMIT)"

# Source files
GO_FILES := $(shell find . -name '*.go' -not -path "./vendor/*")

# Default target
.PHONY: all
all: build

# Build for current platform
.PHONY: build
build: $(BUILD_DIR)/$(BINARY_NAME)

$(BUILD_DIR)/$(BINARY_NAME): $(GO_FILES) VERSION
	@echo "Building $(BINARY_NAME) v$(VERSION) for current platform..."
	@mkdir -p $(BUILD_DIR)
	go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME) ./cmd/bem/

# Build for all platforms
.PHONY: release
release: clean-build
	@echo "Building releases for all platforms..."
	@mkdir -p $(BUILD_DIR)

	@echo "Building Linux AMD64..."
	GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME)-linux-amd64 ./cmd/bem/

	@echo "Building Linux ARM64..."
	GOOS=linux GOARCH=arm64 go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME)-linux-arm64 ./cmd/bem/

	@echo "Building macOS AMD64..."
	GOOS=darwin GOARCH=amd64 go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME)-darwin-amd64 ./cmd/bem/

	@echo "Building macOS ARM64 (Apple Silicon)..."
	GOOS=darwin GOARCH=arm64 go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME)-darwin-arm64 ./cmd/bem/

	@echo "Building Windows AMD64..."
	GOOS=windows GOARCH=amd64 go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME)-windows-amd64.exe ./cmd/bem/

	@echo "Release builds complete!"
	@ls -lh $(BUILD_DIR)/

# Create distribution packages
.PHONY: packages
packages: release
	@echo "Creating distribution packages for v$(VERSION)..."
	@mkdir -p $(DIST_DIR)

	@echo "Creating source archive..."
	@# Leave out the packages from earlier releases that are committed in dist/
	@git archive --format=tar.gz --prefix=$(PACKAGE_NAME)-$(VERSION)/ HEAD . ':(exclude)$(DIST_DIR)' > $(DIST_DIR)/$(PACKAGE_NAME)-$(VERSION)-source.tar.gz
	@git archive --format=zip --prefix=$(PACKAGE_NAME)-$(VERSION)/ HEAD . ':(exclude)$(DIST_DIR)' > $(DIST_DIR)/$(PACKAGE_NAME)-$(VERSION)-source.zip

	@echo "Creating binary archives..."
	# Linux AMD64
	@$(TAR) -czf $(DIST_DIR)/$(PACKAGE_NAME)-$(VERSION)-linux-amd64.tar.gz \
		$(TAR_RENAME)'/$(BINARY_NAME)-linux-amd64/$(BINARY_NAME)/' \
		-C $(BUILD_DIR) $(BINARY_NAME)-linux-amd64

	# Linux ARM64
	@$(TAR) -czf $(DIST_DIR)/$(PACKAGE_NAME)-$(VERSION)-linux-arm64.tar.gz \
		$(TAR_RENAME)'/$(BINARY_NAME)-linux-arm64/$(BINARY_NAME)/' \
		-C $(BUILD_DIR) $(BINARY_NAME)-linux-arm64

	# macOS AMD64
	@$(TAR) -czf $(DIST_DIR)/$(PACKAGE_NAME)-$(VERSION)-darwin-amd64.tar.gz \
		$(TAR_RENAME)'/$(BINARY_NAME)-darwin-amd64/$(BINARY_NAME)/' \
		-C $(BUILD_DIR) $(BINARY_NAME)-darwin-amd64

	# macOS ARM64
	@$(TAR) -czf $(DIST_DIR)/$(PACKAGE_NAME)-$(VERSION)-darwin-arm64.tar.gz \
		$(TAR_RENAME)'/$(BINARY_NAME)-darwin-arm64/$(BINARY_NAME)/' \
		-C $(BUILD_DIR) $(BINARY_NAME)-darwin-arm64

	# Windows AMD64 (zip)
	@rm -f $(DIST_DIR)/$(PACKAGE_NAME)-$(VERSION)-windows-amd64.zip
	@cd $(BUILD_DIR) && zip -q ../$(DIST_DIR)/$(PACKAGE_NAME)-$(VERSION)-windows-amd64.zip $(BINARY_NAME)-windows-amd64.exe
	@cd $(DIST_DIR) && unzip -l $(PACKAGE_NAME)-$(VERSION)-windows-amd64.zip | grep $(BINARY_NAME)

	@echo "Packages created in $(DIST_DIR)/:"
	@ls -lh $(DIST_DIR)/

# Create installer packages: .deb and .rpm (AMD64) and the Windows installer zip
WINDOWS_INSTALLER := bem-windows-installer
WINDOWS_INSTALLER_ZIP := $(PACKAGE_NAME)-$(VERSION)-windows-amd64-installer.zip

.PHONY: installers
installers: check-nfpm release
	@echo "Creating installer packages for v$(VERSION)..."
	@mkdir -p $(DIST_DIR)
	VERSION=$(VERSION) $(NFPM) package --config nfpm.yaml --packager deb --target $(DIST_DIR)/
	VERSION=$(VERSION) $(NFPM) package --config nfpm.yaml --packager rpm --target $(DIST_DIR)/
	@mkdir -p $(BUILD_DIR)/$(WINDOWS_INSTALLER)
	@cp $(BUILD_DIR)/$(BINARY_NAME)-windows-amd64.exe $(BUILD_DIR)/$(WINDOWS_INSTALLER)/$(BINARY_NAME).exe
	@cp packaging/windows/install.bat packaging/windows/install.ps1 packaging/windows/uninstall.ps1 \
		README.md LICENSE $(BUILD_DIR)/$(WINDOWS_INSTALLER)/
	@sed 's/@VERSION@/$(VERSION)/' packaging/windows/INSTALL.txt > $(BUILD_DIR)/$(WINDOWS_INSTALLER)/INSTALL.txt
	@rm -f $(DIST_DIR)/$(WINDOWS_INSTALLER_ZIP)
	@cd $(BUILD_DIR) && zip -qrX ../$(DIST_DIR)/$(WINDOWS_INSTALLER_ZIP) $(WINDOWS_INSTALLER)
	@echo "Installer packages created in $(DIST_DIR)/"

# Stop before the slow builds if nfpm is missing
.PHONY: check-nfpm
check-nfpm:
	@command -v $(NFPM) >/dev/null || { \
		echo "nfpm is needed to build the .deb and .rpm packages."; \
		echo "Install it with 'brew install nfpm' or see https://nfpm.goreleaser.com/install/"; \
		exit 1; }

# Run tests
.PHONY: test
test:
	@echo "Running tests..."
	go test -v ./...

# Remove compiled binaries only, leaving existing packages in dist/ alone
.PHONY: clean-build
clean-build:
	@rm -rf $(BUILD_DIR)

# Clean build artifacts, including everything in dist/
.PHONY: clean
clean:
	@echo "Cleaning build artifacts..."
	@rm -rf $(BUILD_DIR)
	@rm -rf $(DIST_DIR)
	@rm -f bem bem-test
	@echo "Clean complete."

# Display version information
.PHONY: version
version:
	@echo "Version:     $(VERSION)"
	@echo "Build Date:  $(BUILD_DATE)"
	@echo "Git Commit:  $(GIT_COMMIT)"

# Install to system (requires sudo on Linux/macOS)
.PHONY: install
install: build
	@echo "Installing $(BINARY_NAME) to /usr/local/bin..."
	@install -m 755 $(BUILD_DIR)/$(BINARY_NAME) /usr/local/bin/$(BINARY_NAME)
	@echo "Install complete. Run 'bem --version' to verify."

# Uninstall from system
.PHONY: uninstall
uninstall:
	@echo "Uninstalling $(BINARY_NAME)..."
	@rm -f /usr/local/bin/$(BINARY_NAME)
	@echo "Uninstall complete."

# Show help
.PHONY: help
help:
	@echo "BEM Server Build System"
	@echo ""
	@echo "Targets:"
	@echo "  build          Build for current platform"
	@echo "  release        Build for all platforms (Linux, macOS, Windows)"
	@echo "  packages       Create release archives (tar.gz and zip)"
	@echo "  installers     Create .deb, .rpm and Windows installer packages (needs nfpm)"
	@echo "  test           Run tests"
	@echo "  clean          Remove build artifacts"
	@echo "  version        Display version information"
	@echo "  install        Install to /usr/local/bin (requires sudo)"
	@echo "  uninstall      Remove from /usr/local/bin (requires sudo)"
	@echo "  help           Show this help message"
	@echo ""
	@echo "Current version: $(VERSION)"
