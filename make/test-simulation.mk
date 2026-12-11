###############################################################################
###                           Simulation                                    ###
###############################################################################

# Seeds of the seeded simulations. A single seed can land the Cosmos SDK block size model in the
# zero state (seed 99 executes only 438 operations of the Full simulation after C4), so several run.
SIM_SEEDS ?= 1 7 42

test-sim-fullapp:
	echo "Running app simulation test..."
	for seed in $(SIM_SEEDS); do \
		echo "Seed $$seed"; \
		go test -mod=readonly $(APP_DIR) -run=TestFullAppSimulation -Enabled=true \
			-NumBlocks=50 -BlockSize=100 -Commit=true -Seed=$$seed -Period=5 -v -timeout 10m || exit 1; \
	done

test-sim-nondeterminism:
	echo "Running non-determinism test. This may take several minutes..."
	go test -mod=readonly $(APP_DIR) -run TestAppStateDeterminism -Enabled=true \
		-NumBlocks=50 -BlockSize=100 -Commit=true -Period=0 -v -timeout 24h

test-sim-import-export:
	echo "Running application import/export simulation..."
	for seed in $(SIM_SEEDS); do \
		echo "Seed $$seed"; \
		go test -mod=readonly $(APP_DIR) -run=TestAppImportExport -Enabled=true \
			-NumBlocks=50 -BlockSize=100 -Commit=true -Seed=$$seed -Period=5 -v -timeout 10m || exit 1; \
	done

test-sim-after-import:
	echo "Running application simulation-after-import..."
	for seed in $(SIM_SEEDS); do \
		echo "Seed $$seed"; \
		go test -mod=readonly $(APP_DIR) -run=TestAppSimulationAfterImport -Enabled=true \
			-NumBlocks=50 -BlockSize=100 -Commit=true -Seed=$$seed -Period=5 -v -timeout 10m || exit 1; \
	done

test-sims: test-sim-fullapp test-sim-nondeterminism test-sim-import-export test-sim-after-import
