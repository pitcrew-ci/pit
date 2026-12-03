# SPDX-License-Identifier: Apache-2.0
# GoReleaser builds the binary and puts it in a folder for each platform.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETPLATFORM
COPY ${TARGETPLATFORM}/pit /pit
ENTRYPOINT ["/pit"]
